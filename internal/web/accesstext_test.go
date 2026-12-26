package web

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// accessRig starts three prompts on example-org/shop-web the way a person meets them: 41 takes the repository's prompt
// settings (read, push at version 7), 42 is picked as push and pull_request, and 43 starts where the settings give none.
type accessRig struct {
	g   *personRig
	srv *httptest.Server
}

func startedThree(t *testing.T) accessRig {
	t.Helper()
	g := newPersonRig()
	var grants []domain.ForgeGrant
	var version int
	g.withPromptSettings(func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) { return grants, version, nil })
	srv := g.toolPortal(t, func(_ *Config, d *Deps) {
		d.PromptSettings = promptSpecs{grants: func() ([]domain.ForgeGrant, int) { return grants, version }}
		d.Repositories, d.Blocked = shopRepositories(), noRefused{}
	})
	grants, version = []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}, 7
	asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "from the settings"})
	asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "picked", "forge": []any{"push", "pull_request"}})
	grants, version = nil, 0
	asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "none set"})
	grants, version = []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest}}}, 7
	return accessRig{g: g, srv: srv}
}

// listedShop is the repository service over shop-web, which lists it as well as reads it.
type listedShop struct{ *repoFake }

func (l listedShop) Repositories(context.Context) ([]domain.RepositoryInfo, error) {
	return []domain.RepositoryInfo{l.info}, nil
}

func shopRepositories() RepositoryService { return listedShop{&repoFake{info: shopInfo()}} }

// promptSpecs is the repository settings service as far as the prompt access goes.
type promptSpecs struct {
	grants func() ([]domain.ForgeGrant, int)
}

func (p promptSpecs) PromptForge(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) {
	g, v := p.grants()
	return g, v, nil
}

var (
	blockTags = regexp.MustCompile(`</?(?:dt|dd|div|p|li|tr|td|th|dl|h[1-6]|section|main)\b[^>]*>`)
	anyTag    = regexp.MustCompile("<[^>]*>")
)

// sayings is the text of the page as it reads: a block starts a new word, an inline tag does not.
func sayings(markup string) string {
	text := anyTag.ReplaceAllString(blockTags.ReplaceAllString(markup, " "), "")
	return strings.Join(strings.Fields(html.UnescapeString(text)), " ")
}

func (a accessRig) get(t *testing.T, path string, htmx bool) string {
	t.Helper()
	r, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, a.srv.URL+path, http.NoBody)
	r.Header.Set("Authorization", "Bearer mia.session")
	r.Header.Set("Accept", "text/html")
	if htmx {
		r.Header.Set("HX-Request", "true")
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, b)
	}
	return string(b)
}

var accessWords = map[domain.TaskID]string{
	"41": "read, push · from the repository's prompt settings, version 7",
	"42": "push, pull_request · picked when it started",
	"43": "read · the default, as this repository's settings give prompts none",
}

func TestTaskReadSaysTheGitHubAccessATaskStartedWithAndWhy(t *testing.T) {
	a := startedThree(t)
	for id, want := range accessWords {
		text, isErr := asPerson(t, a.srv, "mia.session", "task_read", map[string]any{"task": string(id)})
		if isErr || !strings.Contains(text, "\nGitHub access: "+want+"\n") {
			t.Errorf("task %s: error %v, want a line %q in:\n%s", id, isErr, "GitHub access: "+want, text)
		}
	}
}

func TestTheTaskPageDetailsHaveAGitHubAccessRowSayingTheSameAndWhy(t *testing.T) {
	a := startedThree(t)
	for id, want := range accessWords {
		page := sayings(a.get(t, "/tasks/"+string(id), false))
		if !strings.Contains(page, "GitHub access "+want) {
			t.Errorf("task %s: the page lacks %q in its Details", id, "GitHub access "+want)
		}
	}
}

func TestRepositoryReadSaysWhatPromptsStartWith(t *testing.T) {
	a := startedThree(t)
	text, isErr := asPerson(t, a.srv, "mia.session", "repository_read", map[string]any{"repository": "example-org/shop-web"})
	if isErr || !strings.Contains(text, "\nprompts start with: read, push, pull_request\n") {
		t.Errorf("settings that give access: error %v in:\n%s", isErr, text)
	}
	empty := promptSpecs{grants: func() ([]domain.ForgeGrant, int) { return nil, 0 }}
	srv := a.g.toolPortal(t, func(_ *Config, d *Deps) { d.PromptSettings, d.Repositories = empty, shopRepositories() })
	text, _ = asPerson(t, srv, "mia.session", "repository_read", map[string]any{"repository": "example-org/shop-web"})
	if !strings.Contains(text, "\nprompts start with: read, none set in its prompt settings\n") {
		t.Errorf("settings that give none:\n%s", text)
	}
}

func TestTheRepositoryRowSaysWhatPromptsStartWithOnlyWhenTheSettingsSetIt(t *testing.T) {
	a := startedThree(t)
	for path, htmx := range map[string]bool{"/api/repositories/github.com/example-org/shop-web": true, "/repositories/github.com/example-org/shop-web": false} {
		row := sayings(a.get(t, path, htmx))
		if !strings.Contains(row, "Prompts start with read, push, pull_request") {
			t.Errorf("%s lacks what prompts start with in: %s", path, row)
		}
	}
	none := promptSpecs{grants: func() ([]domain.ForgeGrant, int) { return nil, 0 }}
	bare := accessRig{g: a.g, srv: a.g.toolPortal(t, func(_ *Config, d *Deps) {
		d.PromptSettings, d.Repositories, d.Blocked = none, shopRepositories(), noRefused{}
	})}
	if row := sayings(bare.get(t, "/api/repositories/github.com/example-org/shop-web", true)); strings.Contains(row, "Prompts start with") {
		t.Errorf("a repository whose settings set none says it anyway: %s", row)
	}
}

func TestTheStartFormPreselectsTheRepositoryDefaultAndPostsNothingToTakeIt(t *testing.T) {
	var b strings.Builder
	menu := repoMenu{Seen: []domain.Repo{{Host: "github.com", Path: "example-org/shop-web"}}}
	if err := taskBox(menu, false).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	want := []string{
		"<option value=\"default\" data-note=\"starts with this repository's usual GitHub access\" selected data-saves=\"read access\">Repository default</option>",
		"<option value=\"\" data-note=\"no GitHub access\">No GitHub access</option>",
		"<option value=\"read\" data-note=\"reads the repository\">Read the repository</option>",
		"<option value=\"push,pull_request\" data-note=\"opens pull requests\">Push and open a pull request</option>",
	}
	last := -1
	for _, w := range want {
		at := strings.Index(strings.ReplaceAll(got, "&#39;", "'"), w)
		if at < 0 || at < last {
			t.Fatalf("the access options lack %s, in this order, in:\n%s", w, got)
		}
		last = at
	}
	g := newSaveRig(t)
	if w := g.post("/api/tasks", panelForm(url.Values{"forge": {"default"}})); w.Code/100 != 2 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(g.starts) != 1 || !g.starts[0].RepoDefault || len(g.starts[0].Forge) != 0 {
		t.Errorf("starts %+v, want one that takes the repository default and names no access", g.starts)
	}
}

// A saved task states its own access, so the panel says what Save without running writes when the repository default is
// picked: read, as the saved text holds.
func TestSavingATaskWithTheRepositoryDefaultPickedWritesReadAndThePanelSaysSo(t *testing.T) {
	g := newSaveRig(t)
	if w := g.post("/api/task-specs", panelForm(url.Values{"forge": {"default"}})); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f := g.forms[0]; len(f.Access) != 1 || f.Access[0] != domain.ForgeRead {
		t.Errorf("saved access %v, want read", f.Access)
	}
	var b strings.Builder
	if err := savePanel(repoMenu{Save: true}).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(b.String(), "data-saves="); got != 1 || !strings.Contains(b.String(), "selected data-saves=\"read access\">Repository default<") {
		t.Errorf("%d options say what a save writes, want the Repository default alone to say read access in:\n%s", got, b.String())
	}
}

func TestTheAccessRowSaysAnAppliedAskSetItAndHowItStarted(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "acme/app"}
	pushed := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	for source, want := range map[domain.AccessSource]string{
		domain.AccessSettings:  "read, push · set by an applied ask, after starting from the repository's prompt settings, version 7",
		domain.AccessDefault:   "read, push · set by an applied ask, after starting with the default",
		domain.AccessPicked:    "read, push · set by an applied ask, after starting with the access picked",
		domain.AccessSavedTask: "read, push · set by an applied ask, after starting from the saved task",
		domain.AccessUnknown:   "read, push · set by an applied ask",
	} {
		a := domain.StartAccess{Repo: repo, Actions: pushed, Source: source, Version: 7, Changed: true}
		if got := startAccessOf(a).Line(); got != want {
			t.Errorf("%q: %q, want %q", source, got, want)
		}
		if strings.Contains(startAccessOf(a).Line(), "none set") {
			t.Errorf("%q: still says none set after an ask set it", source)
		}
	}
}
