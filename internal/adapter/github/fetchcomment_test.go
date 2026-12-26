package github_test

import (
	"context"
	"encoding/json"
	"fmt"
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

// restComment is the answer to GET /repos/{owner}/{repo}/issues/comments/{comment_id}: the id, the link into the pull
// request or issue (/pull/ or /issues/, then #issuecomment-), the issue's API url, the body, and the user with its numeric id.
// https://docs.github.com/en/rest/issues/comments#get-an-issue-comment
func restComment(id int64, kind string, number int, login string, userID int64, body string) map[string]any {
	utype := "User"
	if strings.HasSuffix(login, "[bot]") {
		utype = "Bot"
	}
	return map[string]any{
		"id": id, "node_id": fmt.Sprintf("IC_%d", id), "url": fmt.Sprintf("https://api.github.com/repos/%s/issues/comments/%d", shop, id),
		"html_url": fmt.Sprintf("https://github.com/%s/%s/%d#issuecomment-%d", shop, kind, number, id), "body": body,
		"user":       map[string]any{"login": login, "id": userID, "type": utype},
		"created_at": "2026-12-26T09:00:00Z", "updated_at": "2026-12-26T09:00:00Z",
		"issue_url": fmt.Sprintf("https://api.github.com/repos/%s/issues/%d", shop, number), "author_association": "COLLABORATOR",
	}
}

// fetchRig is an adapter whose API is the fake with one more route: the comments of docs, by id, and 404 for any other.
// status, when set, answers every comment with it.
func fetchRig(t *testing.T, docs map[int64]map[string]any, status int) (*rig, *github.Adapter) {
	t.Helper()
	r, _ := commentRig(t)
	target, err := url.Parse(r.fake.URL())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", httputil.NewSingleHostReverseProxy(target))
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues/comments/{id}", func(w http.ResponseWriter, req *http.Request) {
		var id int64
		_, _ = fmt.Sscan(req.PathValue("id"), &id)
		doc, ok := docs[id]
		w.Header().Set("Content-Type", "application/json")
		switch {
		case status != 0:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"Server Error"}`))
		case !ok:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found","documentation_url":"https://docs.github.com/rest/issues/comments#get-an-issue-comment"}`))
		default:
			_ = json.NewEncoder(w).Encode(doc)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	a, err := github.New(github.Config{AppID: 17, Key: key, WebhookSecret: []byte(secret), APIBase: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return r, a
}

var shopRepo = domain.Repo{Host: domain.DefaultRepoHost, Path: shop}

func TestACommentIsReadAgainByItsID(t *testing.T) {
	cases := []fetchCase{
		{
			name: "a writer's mention in a pull request", doc: restComment(61, "pull", 90, "kai", 7421, botTag+" add a test"), role: "write",
			want:    domain.Comment{Repo: shopRepo, Number: 90, ID: 61, AuthorID: 7421, Author: "kai", Text: botTag + " add a test", Mentions: true, CanWrite: true},
			unheard: "",
		},
		{
			name: "a writer's mention on a plain issue", doc: restComment(62, "issues", 31, "kai", 7421, botTag+" why does checkout fail?"), role: "write",
			want: domain.Comment{Repo: shopRepo, Number: 31, OnIssue: true, ID: 62, AuthorID: 7421, Author: "kai", Text: botTag + " why does checkout fail?", Mentions: true, CanWrite: true},
		},
		{
			name: "a reader's mention", doc: restComment(63, "issues", 31, "kai", 7421, botTag+" go"), role: "read",
			want:    domain.Comment{Repo: shopRepo, Number: 31, OnIssue: true, ID: 63, AuthorID: 7421, Author: "kai", Text: botTag + " go", Mentions: true},
			unheard: "ignored: kai cannot write to example-org/shop-web",
		},
		{
			name: "a mention by a bot", doc: restComment(64, "pull", 90, "ci-bot[bot]", 99, botTag+" go"), role: "write",
			want:    domain.Comment{Repo: shopRepo, Number: 90, ID: 64, AuthorID: 99, Author: "ci-bot[bot]", Bot: true, Text: botTag + " go", Mentions: true},
			unheard: "ignored: a comment by a bot",
		},
	}
	for _, c := range cases {
		c.check(t)
	}
}

// fetchCase is a comment as GitHub answers for it, the permission its author has, and what the adapter should read of it.
type fetchCase struct {
	name    string
	doc     map[string]any
	role    string
	want    domain.Comment
	unheard string
}

func (c fetchCase) check(t *testing.T) {
	t.Helper()
	r, a := fetchRig(t, map[int64]map[string]any{c.want.ID: c.doc}, 0)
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
	r, a := fetchRig(t, map[int64]map[string]any{65: restComment(65, "pull", 90, "kai", 7421, "never mind, I fixed it")}, 0)
	got, ok, err := a.Comment(context.Background(), shopRepo, 65)
	if err != nil || !ok || got.Mentions || got.Addressed() {
		t.Fatalf("found %v, error %v, comment %+v; want a comment that does not mention the bot", ok, err, got)
	}
	if n := r.fake.Count(http.MethodGet, "/repos/"+shop+"/collaborators/"); n != 0 {
		t.Errorf("%d permission reads for a comment that cannot reach a task, want 0", n)
	}
}

func TestACommentThatIsGoneIsNotFoundAndNotAnError(t *testing.T) {
	_, a := fetchRig(t, nil, 0)
	got, ok, err := a.Comment(context.Background(), shopRepo, 66)
	if err != nil || ok || got != (domain.Comment{}) {
		t.Errorf("found %v, error %v, comment %+v; want none and no error", ok, err, got)
	}
}

func TestAFailedFetchOfACommentIsAnError(t *testing.T) {
	_, a := fetchRig(t, nil, http.StatusInternalServerError)
	if _, ok, err := a.Comment(context.Background(), shopRepo, 67); err == nil || ok {
		t.Errorf("found %v, error %v; want an error", ok, err)
	}
}

func TestACommentWhoseLinkIsNotIntoAnIssueOrPullRequestIsAnError(t *testing.T) {
	doc := restComment(68, "pull", 90, "kai", 7421, botTag+" go")
	doc["html_url"] = "https://github.com/" + shop + "/discussions/4#issuecomment-68"
	_, a := fetchRig(t, map[int64]map[string]any{68: doc}, 0)
	if _, ok, err := a.Comment(context.Background(), shopRepo, 68); err == nil || ok {
		t.Errorf("found %v, error %v; want an error", ok, err)
	}
}
