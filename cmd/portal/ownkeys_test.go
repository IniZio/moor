package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// modelRules are the rules of the two agent keys, to follow a document's own rules.
const modelRules = `  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: ["POST /**"]
  cursor:
    hosts: [api2.cursor.sh]
    credential: cursor
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["POST /**"]
`

// keyedApp is withRepos with the model rules of claude and grok, whose team values are stored.
func keyedApp(t *testing.T) *app {
	t.Helper()
	a := newApp(t)
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	a.setApp(key)
	a.do(put("Mia", 0, goodDoc+modelRules+appDoc(fake.URL()))).has(t, http.StatusOK)
	a.setSecrets(map[string]string{"anthropic/value": modelValue, "cursor/value": modelValue})
	return a
}

func startAs(person, harness string) req {
	return req{
		method: http.MethodPost, path: "/api/tasks", person: person, json: true,
		body: `{"repository":"example-org/shop-web","prompt":"Upgrade Node to 22 in the CI images","harness":"` + harness + `"}`,
	}
}

func TestAPromptStartedWithoutYourKeyIsRefusedNamingTheAgentAndTheKey(t *testing.T) {
	t.Parallel()
	a := keyedApp(t)
	refused := a.do(startAs("Mia", ""))
	refused.has(t, http.StatusConflict, `"agent":"claude"`, `"key":"anthropic"`, `"set_url":"/settings/keys?set=anthropic"`,
		"Not started: claude needs your own anthropic key. Set it at /settings/keys?set=anthropic.")
	refused.lacks(t, modelValue)
	a.do(startAs("Mia", "grok")).has(t, http.StatusConflict, "grok needs your own cursor key", `"key":"cursor"`)
	if got := a.list("Mia", ""); len(got.Tasks) != 0 {
		t.Fatalf("a refused start made %d tasks", len(got.Tasks))
	}
	home := a.do(hx(req{method: http.MethodPost, path: "/api/tasks", person: "Mia", form: url.Values{
		"repository": {"github.com/example-org/shop-web"}, "prompt": {"Upgrade Node to 22 in the CI images"}, "hero": {"1"},
	}}))
	home.has(t, http.StatusConflict, `id="savelive"`, `hx-swap-oob="true"`, "mo-key-refused", "Not started",
		"claude needs your own anthropic key. Your prompt is kept.", `href="/settings/keys?set=anthropic"`, "Set your anthropic key")
	home.lacks(t, `id="newtask"`)
	a.do(ownKeyReq(http.MethodPut, "Mia", "anthropic", firstSecret)).has(t, http.StatusOK)
	a.do(startAs("Mia", "")).has(t, http.StatusCreated, `"started_by":"Mia"`)
	a.do(startAs("Ken", "")).has(t, http.StatusConflict, `"key":"anthropic"`)
}

func TestARerunByHandIsRefusedUntilThePresserHasTheirOwnKey(t *testing.T) {
	t.Parallel()
	a := keyedApp(t)
	a.do(ownKeyReq(http.MethodPut, "Mia", "anthropic", firstSecret)).has(t, http.StatusOK)
	a.do(startAs("Mia", "")).has(t, http.StatusCreated)
	a.play("1", stateRow(t0, "queued", "done", "published"))
	a.do(req{method: http.MethodPost, path: "/api/tasks/1/retry", person: "Ken", json: true, body: "{}"}).
		has(t, http.StatusConflict, `"key":"anthropic"`, `"set_url":"/settings/keys?set=anthropic"`)
	toast := a.do(hx(req{method: http.MethodPost, path: "/api/tasks/1/retry", person: "Ken"}))
	toast.has(t, http.StatusConflict, "Not started: claude needs your own anthropic key.", "Set your anthropic key")
	a.do(ownKeyReq(http.MethodPut, "Ken", "anthropic", secondSecret)).has(t, http.StatusOK)
	a.do(hx(req{method: http.MethodPost, path: "/api/tasks/1/retry", person: "Ken"})).has(t, http.StatusOK, "Started task #")
}

func TestARunByHandNeedsTheRunnersKeyWhileAWebhookTaskUsesTheTeams(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.do(put("Mia", 1, appDoc(r.fake.URL())+"rules:\n"+modelRules)).has(t, http.StatusOK)
	r.setSecrets(map[string]string{"anthropic/value": modelValue})
	hooked := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.runOn("PR evidence", prLink).has(t, http.StatusConflict, `"key":"anthropic"`, "claude needs your own anthropic key")
	r.do(ownKeyReq(http.MethodPut, "Ken", "anthropic", firstSecret)).has(t, http.StatusOK)
	ran := r.runTask("PR evidence", prLink)
	r.do(get("Mia", "/tasks/"+ran)).has(t, http.StatusOK, "· Ken&#39;s key")
	r.do(get("Mia", "/tasks/"+string(hooked))).has(t, http.StatusOK, "· organisation key")
}

func TestSettingsListsYourKeysFirstAndConnectionsKeepsTheTeamsAgentKeysApart(t *testing.T) {
	t.Parallel()
	a := keyedApp(t)
	page := a.do(get("Mia", "/settings/connections"))
	page.has(t, http.StatusOK, `aria-label="You"`, `href="/settings/keys"`, "Your keys", `<span class="mo-st-warn">2 missing</span>`,
		"Agent keys", "Only for saved tasks that start on a schedule or a GitHub event. A task a person starts uses that person&#39;s own key.")
	list := page.body[strings.Index(page.body, `class="mo-set-nav"`):]
	if you, repos := strings.Index(list, ">Your keys<"), strings.Index(list, ">Repositories<"); you < 0 || repos < you {
		t.Errorf("Your keys at %d, Repositories at %d: want Your keys first", you, repos)
	}
	agent := page.body[strings.Index(page.body, "Agent keys"):]
	if !strings.Contains(agent, `data-key="anthropic/value"`) || strings.Contains(agent, `data-key="shop-staging/value"`) {
		t.Errorf("the Agent keys group holds the wrong rows")
	}
	a.do(ownKeyReq(http.MethodPut, "Mia", "cursor", firstSecret)).has(t, http.StatusOK)
	a.do(get("Mia", "/settings/keys")).has(t, http.StatusOK, `id="setnote-keys"`, "1 missing")
}

func TestHomeSaysTheAgentNeedsYourKeyBeforeThePress(t *testing.T) {
	t.Parallel()
	a := keyedApp(t)
	a.do(ownKeyReq(http.MethodPut, "Mia", "cursor", firstSecret)).has(t, http.StatusOK)
	home := a.do(get("Mia", "/"))
	home.has(t, http.StatusOK, `class="mo-key-warn"`, "claude needs your own anthropic key.", `href="/settings/keys?set=anthropic"`, `data-key="anthropic"`)
	home.lacks(t, `data-key="cursor"`)
	a.do(ownKeyReq(http.MethodPut, "Mia", "anthropic", secondSecret)).has(t, http.StatusOK)
	a.do(get("Mia", "/")).lacks(t, "claude needs your own", `data-key="anthropic"`)
}

func TestASavedTaskSaysWhoseKeyItsRunsUse(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/audit.yaml": auditSpec, "tasks/notes.yaml": "name: Notes\non:\n  workflow_dispatch:\nprompt: Write notes.\n"})
	r.do(get("Mia", "/saved/audit")).lacks(t, "organisation key")
	r.do(put("Mia", 1, appDoc(r.fake.URL())+"rules:\n"+modelRules)).has(t, http.StatusOK)
	r.do(get("Mia", "/saved/audit")).has(t, http.StatusOK, "· organisation key on its own, your key when you run it")
	notes := r.do(get("Mia", "/saved/notes"))
	notes.has(t, http.StatusOK, "· your key when you run it")
	notes.lacks(t, "organisation key")
}

func TestTheRunPageNamesWhoseKeyTheAgentUses(t *testing.T) {
	t.Parallel()
	a := keyedApp(t)
	mine, event := seeded("41", 1, domain.Running, "mia@example.com"), fromSpec(seeded("42", 2, domain.Running, ""), "audit")
	mine.Harness, event.Harness = "claude", "claude"
	a.seed(mine, event)
	for id, want := range map[string]string{"41": "· mia&#39;s key", "42": "· organisation key"} {
		a.do(get("Ken", "/tasks/"+id)).has(t, http.StatusOK, want)
	}
}
