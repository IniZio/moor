package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const commentURL = "https://github.com/example-org/shop-web/pull/58#issuecomment-4411"

func githubLine(ref, by, url, text string) domain.MessageData {
	return domain.MessageData{
		Role: domain.RolePerson, Text: text, Source: domain.SourceTyped, ID: "github-comment-" + ref,
		Origin: &domain.Origin{Surface: "GitHub", Account: by, Ref: ref, URL: url},
	}
}

func mentionThread(lines ...domain.MessageData) thread {
	s := new(script)
	for i, l := range lines {
		s.add(sec(i+1), domain.KindMessage, l)
	}
	return threadWith(domain.Task{State: domain.Running, Harness: "claude"}, nil, s.rows, nil, "")
}

// A line that came from a comment on GitHub names its writer there, and the name opens the comment in a new tab, as the
// pull request row opens the pull request.
func TestTheNameOverAMentionOpensTheCommentOnGitHubInANewTab(t *testing.T) {
	th := mentionThread(githubLine("4411", "kai", commentURL, "@moor-app cover the empty case"))
	if len(th.Items) != 1 || th.Items[0].By != "kai on GitHub" || th.Items[0].ByURL != commentURL {
		t.Fatalf("items = %+v, want one line by kai on GitHub with the comment's address", th.Items)
	}
	html := renderOf(t, messageRow(th.Items[0]))
	want := `<a href="` + commentURL + `" target="_blank" rel="noopener noreferrer">kai on GitHub`
	if !strings.Contains(html, want) {
		t.Errorf("the name does not link the comment, want %q in:\n%s", want, html)
	}
}

// Each comment is its own address, so two in a row by the same account each keep their name and link, which a run of one
// person's typed lines would not.
func TestTwoMentionsInARowByOneAccountEachLinkTheirOwnComment(t *testing.T) {
	other := "https://github.com/example-org/shop-web/pull/58#issuecomment-4412"
	th := mentionThread(githubLine("4411", "kai", commentURL, "one"), githubLine("4412", "kai", other, "two"))
	html := renderOf(t, threadItems(runView{}, th.Items))
	for _, url := range []string{commentURL, other} {
		if !strings.Contains(html, `href="`+url+`"`) {
			t.Errorf("no link to %s in:\n%s", url, html)
		}
	}
}

// A person's line typed in moor has no address to link, and a comment's address that is not a web page is not linked as
// one.
func TestOnlyAMentionWithAWebAddressLinksItsName(t *testing.T) {
	typed := renderOf(t, messageRow(threadItem{Kind: itemPerson, By: "Ana", Paras: []string{"hers"}}))
	if strings.Contains(typed, "<a ") {
		t.Errorf("a line typed in moor links its name:\n%s", typed)
	}
	bad := renderOf(t, messageRow(threadItem{Kind: itemPerson, By: "kai on GitHub", ByURL: "javascript:alert(1)", Paras: []string{"x"}}))
	if strings.Contains(bad, "javascript:") {
		t.Errorf("a script address reached the page:\n%s", bad)
	}
}

// The reply on GitHub links to its line in moor by the line's id, so the row carries it, and a line typed in moor, whose id
// is only for de-duplication, carries none.
func TestAMentionRowCarriesTheIdItsLinkFromGitHubLandsOn(t *testing.T) {
	th := mentionThread(githubLine("4411", "kai", commentURL, "x"))
	html := renderOf(t, threadItems(runView{}, th.Items))
	if !strings.Contains(html, `id="github-comment-4411"`) {
		t.Errorf("the row has no id to land on:\n%s", html)
	}
	typed := mentionThread(domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "x", Source: domain.SourceTyped, ID: "l1"})
	if h := renderOf(t, threadItems(runView{}, typed.Items)); strings.Contains(h, `id="l1"`) {
		t.Errorf("a typed line carries its de-duplication id as an anchor:\n%s", h)
	}
}

// The repository page says what a mention of the App on a pull request does, and where the App's Issues permission
// changes that. It names the App, so it is left out while the App's name is not known, and where the App is removed.
func TestTheRepositoryPageSaysWhereAMentionGoes(t *testing.T) {
	const want = "Mentioning @moor-app on a pull request a task opened sends that line to the task; where the GitHub App lacks the Issues permission, a mention gets a reply but no reaction."
	if html := renderOf(t, repositoryBody(repoRowView{Name: "example-org/shop-web", Can: "push", AppSlug: "moor-app"})); !strings.Contains(html, want) {
		t.Errorf("the repository page lacks %q in:\n%s", want, html)
	}
	for name, v := range map[string]repoRowView{
		"no app name": {Name: "example-org/shop-web", Can: "push"},
		"app removed": {Name: "example-org/shop-web", Can: "not installed", AppSlug: "moor-app"},
	} {
		if html := renderOf(t, repositoryBody(v)); strings.Contains(html, "Mentioning") {
			t.Errorf("%s: the page still says it:\n%s", name, html)
		}
	}
}

type namedApp string

func (n namedApp) Slug(context.Context) string { return string(n) }

// Both ways to the repository page, whole and as the row's own refresh, carry the sentence once the portal knows its App.
func TestTheRepositoryPagesNameTheAppInTheSentenceAboutMentions(t *testing.T) {
	a := startedThree(t)
	srv := a.g.toolPortal(t, func(_ *Config, d *Deps) {
		d.Repositories, d.Blocked, d.App = shopRepositories(), noRefused{}, namedApp("moor-app")
	})
	rig := accessRig{g: a.g, srv: srv}
	for path, htmx := range map[string]bool{"/api/repositories/github.com/example-org/shop-web": true, "/repositories/github.com/example-org/shop-web": false} {
		if page := rig.get(t, path, htmx); !strings.Contains(page, "Mentioning @moor-app on a pull request a task opened") {
			t.Errorf("%s lacks the sentence about mentions in: %s", path, page)
		}
	}
	if page := a.get(t, "/repositories/github.com/example-org/shop-web", false); strings.Contains(page, "Mentioning") {
		t.Errorf("a portal that does not know its App says it anyway: %s", page)
	}
}
