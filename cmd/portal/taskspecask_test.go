package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

var docsSite = domain.Repo{Host: "github.com", Path: "example-org/docs-site"}

const docsLine = "    \"example-org/docs-site\": [read]\n"

type taskSpecAsk struct {
	ID       int64  `json:"id"`
	Answer   string `json:"answer"`
	TaskSpec *struct {
		File string `json:"file"`
		Base int    `json:"base"`
		Text string `json:"text"`
	} `json:"task_spec"`
}

func toolCallWith(id, token, tool string, args map[string]any) req {
	r := toolCall(id, token, tool)
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	r.body = string(body)
	return r
}

// propose calls the task's propose tool as its agent does, and gives the text the model reads and whether it is an error.
func (a *app) propose(id string, args map[string]any) (string, bool) {
	a.t.Helper()
	return toolText(a.t, a.do(toolCallWith(id, a.taskToken(id), "propose", args)))
}

// startOwn starts a prompt task on shop-web that may read it, as the new-task form does, which writes its own spec v1,
// and has its agent running.
func (a *app) startOwn(id string) string {
	a.t.Helper()
	svc := a.service()
	_, err := svc.StartByPerson(context.Background(), task.StartInput{
		ID: domain.TaskID(id), Repo: shopWeb, Prompt: "Look around", By: "Mia",
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	})
	if err != nil {
		a.t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := svc.Report(context.Background(), domain.TaskID(id), r); err != nil {
			a.t.Fatal(err)
		}
	}
	v, err := a.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile(domain.TaskID(id)))
	if err != nil || v.N != 1 {
		a.t.Fatalf("own spec of %s: %+v, %v", id, v, err)
	}
	return v.Text
}

func withDocs(t *testing.T, text string) string {
	t.Helper()
	at := strings.Index(text, "    \".\": [read]\n")
	if at < 0 {
		t.Fatalf("no read line in %q", text)
	}
	end := at + len("    \".\": [read]\n")
	return text[:end] + docsLine + text[end:]
}

func (a *app) taskSpecAsks(id string) []taskSpecAsk {
	a.t.Helper()
	var out struct{ Asks []taskSpecAsk }
	got := a.do(get("Mia", "/api/tasks/"+id+"/asks"))
	if err := json.Unmarshal([]byte(got.body), &out); err != nil {
		a.t.Fatalf("asks of %s: %v %s", id, err, got.body)
	}
	return out.Asks
}

func (a *app) answerAsk(id string, ask int64, answer string) reply {
	a.t.Helper()
	path := "/api/tasks/" + id + "/asks/" + strconv.FormatInt(ask, 10) + "/answer"
	return a.do(req{method: http.MethodPost, path: path, person: "Mia", json: true, body: `{"answer":"` + answer + `"}`})
}

func (a *app) loadTask(id string) domain.Task {
	a.t.Helper()
	got, err := a.store().Load(context.Background(), domain.TaskID(id))
	if err != nil {
		a.t.Fatal(err)
	}
	return got
}

func grantsDocs(p any) bool {
	b, _ := json.Marshal(p)
	return strings.Contains(string(b), `{"host":"github.com","path":"example-org/docs-site"}`)
}

// githubRules gives the rig's GitHub App credential to the proxies, so a policy names the repositories it is added on.
func githubRules(r *hookRig) {
	cur := r.current()
	rules := "rules:\n  github:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: \"*\"\n"
	r.do(put("Mia", cur.Version, cur.Text+rules)).has(r.t, http.StatusOK)
}

func TestAPromptTaskProposesTheGrantItWasRefusedAndAnApplyReachesTheSameRunOnTheOtherReplica(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	githubRules(r)
	v1 := r.startOwn("61")
	read, isErr := r.propose("61", nil)
	if isErr || !strings.Contains(read, "this task's spec, task/61 v1, follows") || !strings.Contains(read, "\n```yaml\n"+v1+"```\n") {
		t.Fatalf("error %v, the read:\n%s", isErr, read)
	}
	v2 := withDocs(t, v1)
	text, isErr := r.propose("61", map[string]any{"why": "Read the docs\n\nThe guide lives in docs-site.", "task_spec": v2})
	if isErr || text != "Proposed a change to this task's spec over v1. A person applies or drops it on the task page; the decision arrives as a message that starts \"moor answer to ask 1:\". End your turn to wait for it, or carry on with work that does not need it.\n" {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if got := r.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Fatalf("before Apply the task is at spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
	page := r.do(get("Mia", "/tasks/61"))
	page.has(t, http.StatusOK, "claude proposes a change to this task", "over v1", "Read the docs",
		"Its permissions reach this task once applied.", `data-answer="Apply"`, `data-answer="Drop"`)
	page.hasDiffLine(t, "added", `+     "example-org/docs-site": [read]`)
	page.lacks(t, "does not change this task")
	r.do(get("Mia", "/api/tasks?for=you")).has(t, http.StatusOK, "saved task change: Read the docs")

	asks := r.taskSpecAsks("61")
	if len(asks) != 1 || asks[0].TaskSpec == nil || asks[0].TaskSpec.File != "task/61" || asks[0].TaskSpec.Base != 1 {
		t.Fatalf("asks %+v, want one over task/61 v1", asks)
	}
	appliedOnOneReplicaReachesTheOther(t, r, asks[0].ID, v2)
}

func TestADropFromTheInboxDecidesATaskSpecProposalAndTakesItOutOfWaiting(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	githubRules(r)
	v1 := r.startOwn("62")
	r.propose("62", nil)
	r.propose("62", map[string]any{"why": "Read the docs\n\nThe guide lives in docs-site.", "task_spec": withDocs(t, v1)})
	r.do(get("Mia", "/inbox")).has(t, http.StatusOK, "Read the docs", "Version 1 → 2", `name="pick" value="Apply"`, `name="pick" value="Drop"`, `>+</span>`)
	asks := r.taskSpecAsks("62")
	path := "/inbox/tasks/62/asks/" + strconv.FormatInt(asks[0].ID, 10) + "/answer"
	r.do(req{method: http.MethodPost, path: path, person: "Mia", form: url.Values{"pick": {"Drop"}}, headers: map[string]string{"HX-Request": "true"}}).
		has(t, http.StatusOK, "Dropped. Moved to Done.")
	r.do(get("Mia", "/inbox?list=done")).has(t, http.StatusOK, "You dropped: Read the docs")
	if spec, err := r.store().LatestTaskSpec(context.Background(), "task/62"); err != nil || spec.N != 1 {
		t.Fatalf("task/62 is at v%d (%v) after a drop, want v1", spec.N, err)
	}
}

func appliedOnOneReplicaReachesTheOther(t *testing.T, r *hookRig, ask int64, v2 string) {
	other := newAppOn(t, r.dsn, func(c *config) { c.homeDir, c.publicURL = r.cfg.homeDir, r.cfg.publicURL })
	tk := newTokens(r.key)
	before := other.boxPolicy(tk, "61")
	r.answerAsk("61", ask, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	spec, err := r.store().LatestTaskSpec(context.Background(), "task/61")
	if err != nil || spec.N != 2 || spec.Text != v2 || spec.SavedBy != "Mia" || !strings.HasPrefix(spec.Note, "Read the docs") {
		t.Fatalf("task/61 v%d by %q note %q (%v), want v2 the proposal saved by Mia with its reason", spec.N, spec.SavedBy, spec.Note, err)
	}
	got := r.loadTask("61")
	if got.SpecVersion != 2 || !slices.Equal(got.Grant(docsSite), []domain.ForgeAction{domain.ForgeRead}) || !slices.Equal(got.Grant(shopWeb), []domain.ForgeAction{domain.ForgeRead}) {
		t.Fatalf("after Apply the task is at spec v%d with repos %+v", got.SpecVersion, got.Repos)
	}
	after := other.boxPolicy(tk, "61")
	if grantsDocs(before) || !grantsDocs(after) {
		t.Errorf("the other replica's policy names docs-site granted before Apply %v, after it %v", grantsDocs(before), grantsDocs(after))
	}
	r.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, "Apply · ")
}

func TestAProposalOnAnOwnSpecThatMovedOnGoesStaleAndTheApplyAnswersWithTheNewestText(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	if _, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)}); isErr {
		t.Fatal("the proposal was refused")
	}
	newer := strings.Replace(v1, "Look around", "Look around twice", 1)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "task/61", Base: 1, Text: newer, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	ask := a.taskSpecAsks("61")[0]
	got := a.answerAsk("61", ask.ID, "Apply")
	got.has(t, http.StatusConflict, `"newest":2`, `"version":2`, `"stale":"The saved task changed first, so nothing was applied."`)
	got.lacks(t, "repository", "organisation")
	var body struct{ Text string }
	if err := json.Unmarshal([]byte(got.body), &body); err != nil || body.Text != newer {
		t.Errorf("the stale answer's text %q (%v), want v2's", body.Text, err)
	}
	if asks := a.taskSpecAsks("61"); asks[0].Answer != domain.StaleAnswer {
		t.Errorf("ask %+v, want it stale", asks[0])
	}
	if task := a.loadTask("61"); task.SpecVersion != 1 || task.Grant(docsSite) != nil {
		t.Errorf("after a stale Apply the task is at spec v%d with docs %v", task.SpecVersion, task.Grant(docsSite))
	}
	a.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, "stale: the saved task moved on past v1")
}

func TestATaskSpecProposalIsCheckedLikeASaveAndAForgeHostAloneIsRefused(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	for name, c := range map[string]struct{ text, want string }{
		"no trigger":         {"name: p\nprompt: p\n", `missing required key "on"`},
		"hosts":              {v1 + "", ""},
		"the same text":      {v1, "the same as v1"},
		"a bad forge action": {strings.Replace(v1, "[read]", "[deploy]", 1), "deploy"},
	} {
		if name == "hosts" {
			c.text = strings.Replace(v1, "permissions:\n", "permissions:\n  hosts: [github.com]\n", 1)
			c.want = "github.com is GitHub's host: list the requests the task makes on it"
		}
		text, isErr := a.propose("61", map[string]any{"why": "Change it", "task_spec": c.text})
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: error %v, text %q, want a tool error with %q", name, isErr, text, c.want)
		}
	}
	if text, isErr := a.propose("61", map[string]any{"why": "Both", "task_spec": v1, "repo_spec": "hosts: []\n"}); !isErr || !strings.Contains(text, "give one target") {
		t.Errorf("two kinds at once: error %v, text %q", isErr, text)
	}
	if asks := a.taskSpecAsks("61"); len(asks) != 0 {
		t.Errorf("asks %+v, want none", asks)
	}
}

// fromSavedSpec is a task an event started from version 1 of the saved spec kept in moor.
func fromSavedSpec(t domain.Task, spec string) domain.Task {
	t = fromSpec(t, spec)
	t.SpecVersion = 1
	return t
}

func TestATaskStartedFromTheHomesSavedSpecTakesNoProposal(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.seed(fromSpec(seeded("44", 1, domain.Running, "Mia"), "pr-evidence"))
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if text, isErr := a.propose("44", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, evidenceSpec)}); !isErr || !strings.Contains(text, "this task started from tasks/pr-evidence.yaml in the organisation's home, not from a version kept in moor") {
		t.Errorf("a task started from the home's spec: error %v, text %q", isErr, text)
	}
}

func TestAProposalOnASavedSpecSavesItsNextVersionAndItsPermissionsReachThisRun(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(fromSavedSpec(seeded("45", 1, domain.Running, "Mia"), "pr-evidence"))
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/pr-evidence.yaml", Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := hostRule(a.boxPolicy(tk, "45"), "fonts.example.com"); ok {
		t.Fatal("fonts.example.com is allowed before the Apply")
	}
	proposed := strings.Replace(withDocs(t, evidenceSpec), "permissions:\n", "permissions:\n  hosts:\n    - fonts.example.com\n", 1)
	text, isErr := a.propose("45", map[string]any{"why": "Read the docs", "task_spec": proposed})
	if isErr || text != "Proposed a change to task spec tasks/pr-evidence.yaml over v1. A person applies or drops it on the task page; the decision arrives as a message that starts \"moor answer to ask 1:\". End your turn to wait for it, or carry on with work that does not need it.\n" {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	page := a.do(get("Mia", "/tasks/45"))
	page.has(t, http.StatusOK, "The agent proposes a change to saved task tasks/pr-evidence.yaml", "Its permissions reach this task once applied.")
	page.lacks(t, "this run keeps its permissions")
	ask := a.taskSpecAsks("45")[0]
	a.answerAsk("45", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	v, err := a.store().LatestTaskSpec(context.Background(), "tasks/pr-evidence.yaml")
	got := a.loadTask("45")
	if err != nil || v.Text != proposed || got.SpecVersion != 2 || v.N != 2 || !slices.Equal(got.Grant(docsSite), []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("after Apply the saved spec is v%d (%v) and the run at v%d with repos %+v, want both at v2, the proposal, with docs-site", v.N, err, got.SpecVersion, got.Repos)
	}
	p := a.boxPolicy(tk, "45")
	if r, ok := hostRule(p, "fonts.example.com"); !ok || r.Credential != "" || !grantsDocs(p) {
		t.Errorf("task 45's fonts.example.com rules %+v, docs-site granted %v: want the host line and the grant the Apply saved", rulesFor(p, "fonts.example.com"), grantsDocs(p))
	}
	if !a.noted("45", "tasks/pr-evidence.yaml v2 applied by Mia: its permissions reach this run") {
		t.Error("task 45's record does not say it holds v2's permissions")
	}
}

// noted says whether the task's record holds a note with text.
func (a *app) noted(id, text string) bool {
	a.t.Helper()
	rows, err := a.store().EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		a.t.Fatal(err)
	}
	return slices.ContainsFunc(rows, func(r domain.EventRow) bool {
		return r.Kind == domain.KindNote && strings.Contains(string(r.Data), text)
	})
}

func TestATasksAgentCannotApplyItsOwnTaskSpecProposalThroughTheDeskAskRoute(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	if text, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	asks, err := a.store().Asks(context.Background(), "61")
	if err != nil || len(asks) != 1 {
		t.Fatalf("asks %+v (%v), want the one proposal", asks, err)
	}
	a.do(deskAnswer("61", a.taskToken("61"), asks[0].Key, "question", "Apply")).has(t, http.StatusConflict, "a person decides a proposal")
	if v, err := a.store().LatestTaskSpec(context.Background(), "task/61"); err != nil || v.N != 1 {
		t.Errorf("task/61 v%d (%v), want v1 untouched", v.N, err)
	}
	if got := a.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Errorf("the desk route moved the task to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
	if got := a.taskSpecAsks("61"); len(got) != 1 || got[0].Answer != "" {
		t.Errorf("asks %+v, want the one proposal unanswered", got)
	}
}

func TestATaskFromBeforeOwnSpecsGetsItsVersionOneFromItsRowBeforeTheProposal(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	row := a.loadTask("41")
	v1 := domain.OwnSpecText(domain.OwnSpecForm{Prompt: row.Prompt, ReviewPrompt: row.ReviewPrompt, Harness: row.Harness, Forge: domain.GrantsOf(row.Repos, row.Repo)})
	v2 := strings.Replace(v1, "on:\n  workflow_dispatch:\n", "on:\n  workflow_dispatch:\npermissions:\n  forge:\n"+docsLine, 1)
	if text, isErr := a.propose("41", map[string]any{"why": "Read the docs", "task_spec": v2}); isErr || !strings.Contains(text, "over v1") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if v, err := a.store().TaskSpecAt(context.Background(), "task/41", 1); err != nil || v.Text != v1 || v.SavedBy != "Mia" {
		t.Fatalf("task/41 v1 %+v (%v), want the row's spec by its starter", v, err)
	}
	ask := a.taskSpecAsks("41")[0]
	a.answerAsk("41", ask.ID, "Apply").has(t, http.StatusOK)
	if got := a.loadTask("41"); got.SpecVersion != 2 || got.Grant(docsSite) == nil {
		t.Errorf("after Apply task 41 is at spec v%d with repos %+v", got.SpecVersion, got.Repos)
	}
}

func TestAnOwnSpecProposalThatChangesThePromptSaysItDoesNotChangeThisRun(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	v2 := withDocs(t, strings.Replace(v1, "Look around", "Look around the docs", 1))
	if _, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": v2}); isErr {
		t.Fatal("the proposal was refused")
	}
	a.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, "Its permissions reach this task once applied. Its other changes are saved but do not change this task.")
	a.answerAsk("61", a.taskSpecAsks("61")[0].ID, "Apply").has(t, http.StatusOK)
	if got := a.loadTask("61"); got.Prompt != "Look around" || got.Grant(docsSite) == nil {
		t.Errorf("after Apply the task's prompt is %q and docs %v", got.Prompt, got.Grant(docsSite))
	}
}

// A build from before task spec proposals keeps a repository spec proposal in the columns it knows; this one applies it.
func TestARepoSpecProposalAnOlderReplicaKeptAppliesOnThisOne(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	conn, err := pgx.Connect(context.Background(), a.dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if _, err := conn.Exec(context.Background(), "INSERT INTO asks (task_id, call_key, kind, text, options, branch, change, repo_spec_base, repo_spec_text, expires_at, delivery) "+
		"VALUES ('41', 'old', 'propose', 'Allow fonts', '[]', '', '', 0, $1, NULL, '')", specFonts); err != nil {
		t.Fatal(err)
	}
	ask := a.taskSpecAsks("41")[0]
	a.answerAsk("41", ask.ID, "Apply").has(t, http.StatusOK)
	if v, err := a.store().LatestRepoSpec(context.Background(), shopWeb); err != nil || v.Text != specFonts {
		t.Errorf("repo spec %+v (%v), want the older replica's proposal applied", v, err)
	}
}

func TestAServiceTokenCannotApplyATaskSpecProposal(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	v1 := r.startOwn("61")
	if _, isErr := r.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)}); isErr {
		t.Fatal("the proposal was refused")
	}
	var listed struct{ Asks []taskSpecAsk }
	if err := json.Unmarshal([]byte(r.do(asService(http.MethodGet, "/api/tasks/61/asks", tok, "")).body), &listed); err != nil || len(listed.Asks) != 1 {
		t.Fatalf("asks %+v, %v", listed, err)
	}
	ask := listed.Asks[0]
	path := "/api/tasks/61/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	r.do(asService(http.MethodPost, path, tok, `{"answer":"Apply"}`)).has(t, http.StatusConflict, "a person decides a proposal")
	if got := r.loadTask("61"); got.SpecVersion != 1 {
		t.Errorf("a service token moved the task to spec v%d", got.SpecVersion)
	}
}

func TestAForgeRefusalOnTheRunPageOffersNoAllowAndPointsToAChangeOfTheTasksSpec(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := `{"task":"41","host":"github.com","port":443,"method":"GET","path":"/example-org/docs-site.git/info/refs","rule":"github-git","entry":"GET /example-org/docs-site.git/info/refs","reason":"forge_not_granted"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Given when the agent&#39;s proposed change to the saved task was applied")
	page.lacks(t, `"action":"allow_task"`, `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`)
}
