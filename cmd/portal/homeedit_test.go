package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

const (
	depFile    = "tasks/dependency-check.yaml"
	depEdited  = "name: Dependency check\nrepositories:\n  - example-org/shop-web\non:\n  schedule:\n    - cron: \"0 6 * * 1\"\nprompt: Check the dependencies and list the majors on the result page.\n"
	depNewer   = "name: Dependency check\nrepositories:\n  - example-org/shop-web\non:\n  schedule:\n    - cron: \"0 7 * * 1\"\nprompt: Check the dependencies at seven.\n"
	editorPath = "/home/edit/" + depFile
	savePath   = "/api/home/files/" + depFile
)

var (
	homeWriter = githubtest.User{ID: 1001, Login: "mia", Name: "Mia Example", Repositories: []string{"example-org/shop-web", homePath}}
	homeReader = githubtest.User{ID: 1002, Login: "ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web"}, ReadOnly: []string{homePath}}
)

// editRig is a portal with its own sign-in, whose home is on a git server that mirrors the fake forge's writes.
type editRig struct {
	t   *testing.T
	gh  *githubtest.Fake
	app *app
}

func newEditRig(t *testing.T) *editRig { return newEditRigFor(t, true) }

// newHeaderEditRig is the rig behind a sign-in proxy, whose header names the person and who has no forge account.
func newHeaderEditRig(t *testing.T) *editRig { return newEditRigFor(t, false) }

func newEditRigFor(t *testing.T, ownSignIn bool) *editRig {
	t.Helper()
	gh := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, githubtest.TokenFor("4242", []string{"team-home"}))
	files := map[string]string{depFile: dependencySpec}
	if _, err := git.Commit("main", files); err != nil {
		t.Fatal(err)
	}
	gh.SetBranchFile(homePath, "main", depFile, dependencySpec)
	api := mirrorWrites(t, gh, git, files)
	a := newApp(t, withSeed(writeSeed(t, appDoc(gh.URL(), key))), func(c *config) {
		c.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()}
		if !ownSignIn {
			return
		}
		c.signIn = signInConfig{mode: signInGitHub, owner: "github.com/9", github: github.IdentityConfig{
			ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: api,
		}}
		if err := c.signIn.check(); err != nil {
			t.Fatal(err)
		}
	})
	r := &editRig{t: t, gh: gh, app: a}
	eventually(t, "the home's first fetch", func() bool {
		if !ownSignIn {
			return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, `"name":"Dependency check"`)
		}
		return strings.Contains(r.as(homeWriter).call(get("", "/api/task-specs")).body, `"name":"Dependency check"`)
	})
	return r
}

// mirrorWrites serves the fake's API and commits each write to the home's main to the git server too.
func mirrorWrites(t *testing.T, gh *githubtest.Fake, git *githometest.Server, files map[string]string) string {
	t.Helper()
	var mu sync.Mutex
	target, _ := url.Parse(gh.URL())
	mirror := httputil.NewSingleHostReverseProxy(target)
	mirror.ModifyResponse = func(resp *http.Response) error {
		prefix := "/repos/" + homePath + "/contents/"
		if resp.Request.Method != http.MethodPut || resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Request.URL.Path, prefix) {
			return nil
		}
		path := strings.TrimPrefix(resp.Request.URL.Path, prefix)
		text, ok := gh.BranchFile(homePath, "main", path)
		mu.Lock()
		defer mu.Unlock()
		if !ok || text == files[path] {
			return nil
		}
		files[path] = text
		if _, err := git.Commit("main", files); err != nil {
			return fmt.Errorf("mirror %s: %w", path, err)
		}
		return nil
	}
	api := httptest.NewServer(mirror)
	t.Cleanup(api.Close)
	return api.URL
}

func (r *editRig) as(u githubtest.User) *browser {
	r.t.Helper()
	r.gh.SignInAs(u)
	b := newBrowser(r.t, r.app)
	if w := b.signIn("/tasks"); w.Code != http.StatusFound {
		r.t.Fatalf("%s signs in: %d %s", u.Login, w.Code, w.Body.String())
	}
	return b
}

func saveForm(text, message, base, to string) req {
	return hx(req{method: http.MethodPost, path: savePath, form: url.Values{"text": {text}, "message": {message}, "base": {base}, "to": {to}}})
}

func TestSaveCommitsTheFileToMainAsTheSignedInPerson(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	mia := r.as(homeWriter)
	mia.call(get("", editorPath)).has(t, http.StatusOK, "Edit Dependency check", "Check the dependencies.", "Commit to main", "Update Dependency check")

	mia.call(saveForm(depEdited, "List the majors", githubtest.BlobOf(dependencySpec), "main")).has(t, http.StatusOK, "Committed", "to main of example-org/team-home as @mia")

	written := r.gh.Written()
	if len(written) != 1 || written[0].By != "mia" || written[0].Branch != "main" || written[0].Message != "List the majors" || written[0].Text != depEdited {
		t.Fatalf("written %+v, want one commit of the edit to main by mia", written)
	}
	mia.call(get("", "/tasks?spec=Dependency+check")).has(t, http.StatusOK, "Check the dependencies and list the majors on the result page.")
}

func TestSaveIsRefusedWhenThatFileChangedAndOffersTheNewerText(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	mia := r.as(homeWriter)
	mia.call(get("", editorPath)).has(t, http.StatusOK, "Check the dependencies.")
	r.gh.SetBranchFile(homePath, "main", depFile, depNewer)

	refused := mia.call(saveForm(depEdited, "List the majors", githubtest.BlobOf(dependencySpec), "main"))
	refused.has(t, http.StatusConflict, "Check the dependencies at seven.", githubtest.BlobOf(depNewer), "changed on main")
	refused.lacks(t, "<textarea")
	if w := r.gh.Written(); len(w) != 0 {
		t.Fatalf("a refused save wrote %+v", w)
	}

	mia.call(saveForm(depEdited, "List the majors", githubtest.BlobOf(depNewer), "main")).has(t, http.StatusOK, "Committed")
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); text != depEdited {
		t.Fatalf("main holds %q after the save on the newer base", text)
	}
}

func TestSaveMainRefusesOffersAPullRequestAndOpensItFromThePersonsBranch(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	r.gh.Protect(homePath, "main")
	mia := r.as(homeWriter)
	base := githubtest.BlobOf(dependencySpec)

	mia.call(saveForm(depEdited, "List the majors", base, "main")).has(t, http.StatusForbidden, "main of example-org/team-home refused", "Retry as a pull request")
	opened := mia.call(saveForm(depEdited, "List the majors", base, "pr"))
	opened.has(t, http.StatusOK, "Opened", "https://github.com/example-org/team-home/pull/")

	prs := r.gh.Opened()
	if len(prs) != 1 || prs[0].Author != "mia" || prs[0].Branch == "main" || !strings.HasPrefix(prs[0].Branch, "moor/mia/") || prs[0].Title != "List the majors" {
		t.Fatalf("opened %+v, want one pull request by mia from her own branch", prs)
	}
	if text, _ := r.gh.BranchFile(homePath, prs[0].Branch, depFile); text != depEdited {
		t.Errorf("%s holds %q, want the edit", prs[0].Branch, text)
	}
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); text != dependencySpec {
		t.Errorf("main changed to %q", text)
	}
}

func TestAPersonWhoCannotPushToTheHomeGetsAReadOnlyEditor(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	ana := r.as(homeReader)
	page := ana.call(get("", editorPath))
	page.has(t, http.StatusOK, "Check the dependencies.", "readonly", "but not push to it")
	page.lacks(t, "Commit to main", ">Save</button>")

	ana.call(saveForm(depEdited, "List the majors", githubtest.BlobOf(dependencySpec), "main")).has(t, http.StatusForbidden)
	if w := r.gh.Written(); len(w) != 0 {
		t.Fatalf("a person who only reads wrote %+v", w)
	}
}

func TestAServiceTokenCannotSaveAHomeFile(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	tok := r.as(homeWriter).mint("nightly")
	form := url.Values{"text": {depEdited}, "message": {"m"}, "base": {githubtest.BlobOf(dependencySpec)}, "to": {"main"}}
	r.app.do(req{method: http.MethodPost, path: savePath, form: form, headers: map[string]string{"Authorization": "Bearer " + tok}}).has(t, http.StatusForbidden, "service token")
	if w := r.gh.Written(); len(w) != 0 {
		t.Fatalf("a service token wrote %+v", w)
	}
}

func TestAPersonTheHeaderNamesGetsAnEditorWhoseSaveOpensAPullRequest(t *testing.T) {
	t.Parallel()
	r := newHeaderEditRig(t)
	page := r.app.do(get("Mia", editorPath))
	page.has(t, http.StatusOK, "Check the dependencies.", ">Save</button>", "Save opens a pull request on example-org/team-home")
	page.lacks(t, "data-readonly", "Commit to main")
}

func TestASaveByAPersonTheHeaderNamesOpensAPullRequestAsTheAppAndLeavesMainAlone(t *testing.T) {
	t.Parallel()
	r := newHeaderEditRig(t)
	save := saveForm(depEdited, "List the majors", githubtest.BlobOf(dependencySpec), "main")
	save.person = "Mia"
	opened := r.app.do(save)
	opened.has(t, http.StatusOK, "Opened a pull request on example-org/team-home", "https://github.com/example-org/team-home/pull/")

	prs := r.gh.Opened()
	if len(prs) != 1 || prs[0].Author != githubtest.AppLogin || !strings.HasPrefix(prs[0].Branch, "moor/") || prs[0].Title != "List the majors" || !strings.Contains(prs[0].Body, "Mia") {
		t.Fatalf("opened %+v, want one pull request by the App from a moor/ branch that names Mia", prs)
	}
	if text, _ := r.gh.BranchFile(homePath, prs[0].Branch, depFile); text != depEdited {
		t.Errorf("%s holds %q, want the edit", prs[0].Branch, text)
	}
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); text != dependencySpec {
		t.Errorf("main changed to %q", text)
	}
}

func TestNoOneTheHeaderNamesCanOpenTheEditorOrSave(t *testing.T) {
	t.Parallel()
	r := newHeaderEditRig(t)
	r.app.do(get("", editorPath)).has(t, http.StatusUnauthorized)
	r.app.do(saveForm(depEdited, "List the majors", githubtest.BlobOf(dependencySpec), "pr")).has(t, http.StatusUnauthorized)
	if prs := r.gh.Opened(); len(prs) != 0 {
		t.Fatalf("a request with no person opened %+v", prs)
	}
}
