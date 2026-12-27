package github_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

var shopRepo = domain.Repo{Host: domain.DefaultRepoHost, Path: shop}

// fetchRig is the adapter on the fake GitHub, which answers GET /repos/{owner}/{repo}/issues/comments/{id} for the
// comments it keeps and 404 for any other.
func fetchRig(t *testing.T) (*rig, *github.Adapter) {
	t.Helper()
	r, _ := commentRig(t)
	return r, r.adapter
}

func TestACommentIsReadAgainByItsID(t *testing.T) {
	kai, bot := githubtest.UserID("kai"), githubtest.UserID("ci-bot[bot]")
	cases := []fetchCase{
		{
			name: "a writer's mention in a pull request", said: githubtest.Comment{ID: 61, Number: 90, Author: "kai", Body: botTag + " add a test"}, role: "write",
			want:    domain.Comment{Repo: shopRepo, Number: 90, ID: 61, AuthorID: kai, Author: "kai", Text: botTag + " add a test", Ask: "add a test", Mentions: true, CanWrite: true},
			unheard: "",
		},
		{
			name: "a writer's mention on a plain issue", said: githubtest.Comment{ID: 62, Number: 31, OnIssue: true, Author: "kai", Body: botTag + " why does checkout fail?"}, role: "write",
			want: domain.Comment{Repo: shopRepo, Number: 31, OnIssue: true, ID: 62, AuthorID: kai, Author: "kai", Text: botTag + " why does checkout fail?", Ask: "why does checkout fail?", Mentions: true, CanWrite: true},
		},
		{
			name: "a reader's mention", said: githubtest.Comment{ID: 63, Number: 31, OnIssue: true, Author: "kai", Body: botTag + " go"}, role: "read",
			want:    domain.Comment{Repo: shopRepo, Number: 31, OnIssue: true, ID: 63, AuthorID: kai, Author: "kai", Text: botTag + " go", Ask: "go", Mentions: true},
			unheard: "ignored: kai cannot write to example-org/shop-web",
		},
		{
			name: "a mention by a bot", said: githubtest.Comment{ID: 64, Number: 90, Author: "ci-bot[bot]", Body: botTag + " go"}, role: "write",
			want:    domain.Comment{Repo: shopRepo, Number: 90, ID: 64, AuthorID: bot, Author: "ci-bot[bot]", Bot: true, Text: botTag + " go", Ask: "go", Mentions: true},
			unheard: "ignored: a comment by a bot",
		},
	}
	for _, c := range cases {
		c.check(t)
	}
}

// fetchCase is a comment the fake GitHub keeps, the permission its author has, and what the adapter should read of it.
type fetchCase struct {
	name    string
	said    githubtest.Comment
	role    string
	want    domain.Comment
	unheard string
}

func (c fetchCase) check(t *testing.T) {
	t.Helper()
	r, a := fetchRig(t)
	c.said.Repo = shop
	r.fake.AddComment(c.said)
	r.fake.SetPermission(shop, c.want.Author, c.role)
	got, ok, err := a.Comment(context.Background(), shopRepo, c.want.ID)
	if err != nil || !ok {
		t.Fatalf("%s: found %v, error %v", c.name, ok, err)
	}
	c.want.Action, c.want.Surface, c.want.URL = domain.CommentCreated, "GitHub", got.URL
	if got != c.want {
		t.Errorf("%s: comment\n got %+v\nwant %+v", c.name, got, c.want)
	}
	kind := "/pull/"
	if c.want.OnIssue {
		kind = "/issues/"
	}
	if want := fmt.Sprintf("https://github.com/%s%s%d#issuecomment-%d", shop, kind, c.want.Number, c.want.ID); got.URL != want {
		t.Errorf("%s: URL %q, want %q", c.name, got.URL, want)
	}
	if got.Unheard() != c.unheard {
		t.Errorf("%s: unheard %q, want %q", c.name, got.Unheard(), c.unheard)
	}
}

func TestACommentThatNoLongerMentionsTheBotCostsNoPermissionRead(t *testing.T) {
	r, a := fetchRig(t)
	id := r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: "kai", Body: botTag + " add a test"})
	editOnGitHub(t, r.fake, id, "never mind, I fixed it")
	got, ok, err := a.Comment(context.Background(), shopRepo, id)
	if err != nil || !ok || got.Mentions || got.Addressed() || got.Text != "never mind, I fixed it" {
		t.Fatalf("found %v, error %v, comment %+v; want the edited comment, which does not mention the bot", ok, err, got)
	}
	if n := r.fake.Count(http.MethodGet, "/repos/"+shop+"/collaborators/"); n != 0 {
		t.Errorf("%d permission reads for a comment that cannot reach a task, want 0", n)
	}
}

// editOnGitHub is the comment's author editing it, as PATCH .../issues/comments/{id} does.
func editOnGitHub(t *testing.T, f *githubtest.Fake, id int64, text string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/repos/%s/issues/comments/%d", f.URL(), shop, id), strings.NewReader(fmt.Sprintf("{\"body\":%q}", text)))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit: status %d", resp.StatusCode)
	}
}

// rewriteBody changes what a response says, once, on its way to the adapter.
func rewriteBody(resp *http.Response, from, to string) error {
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read the response: %w", err)
	}
	_ = resp.Body.Close()
	raw = bytes.ReplaceAll(raw, []byte(from), []byte(to))
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	resp.ContentLength = int64(len(raw))
	resp.Header.Set("Content-Length", fmt.Sprint(len(raw)))
	return nil
}

func TestACommentThatIsGoneIsNotFoundAndNotAnError(t *testing.T) {
	r, a := fetchRig(t)
	id := r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: "kai", Body: botTag + " add a test"})
	r.fake.RemoveComment(id)
	for name, id := range map[string]int64{"a deleted comment": id, "an id never given": 66} {
		got, ok, err := a.Comment(context.Background(), shopRepo, id)
		if err != nil || ok || got != (domain.Comment{}) {
			t.Errorf("%s: found %v, error %v, comment %+v; want none and no error", name, ok, err, got)
		}
	}
}

func TestAFailedFetchOfACommentIsAnError(t *testing.T) {
	r, a := fetchRig(t)
	id := r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: "kai", Body: botTag + " go"})
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusInternalServerError})
	if _, ok, err := a.Comment(context.Background(), shopRepo, id); err == nil || ok {
		t.Errorf("found %v, error %v; want an error", ok, err)
	}
}

// GitHub never answers a conversation comment with a link outside a pull request or an issue, so the fake is made to:
// the one answer it gives is changed on its way, to a link into a discussion.
func TestACommentWhoseLinkIsNotIntoAnIssueOrPullRequestIsAnError(t *testing.T) {
	r, _ := fetchRig(t)
	id := r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: "kai", Body: botTag + " go"})
	target, err := url.Parse(r.fake.URL())
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(resp *http.Response) error {
		if strings.Contains(resp.Request.URL.Path, "/issues/comments/") {
			return rewriteBody(resp, "/pull/90#", "/discussions/4#")
		}
		return nil
	}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	a, err := github.New(github.Config{AppID: 17, Key: key, WebhookSecret: []byte(secret), APIBase: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := a.Comment(context.Background(), shopRepo, id); err == nil || ok {
		t.Errorf("found %v, error %v; want an error", ok, err)
	}
}
