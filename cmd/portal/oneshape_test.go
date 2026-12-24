package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	advisoryReport = `{"task":"61","host":"advisories.example.org","port":443,"method":"GET","path":"/","entry":"GET /","reason":"host_not_allowed"}`
	docsReport     = `{"task":"61","host":"github.com","port":443,"method":"GET","path":"/example-org/docs-site.git/info/refs","rule":"github-git","entry":"GET /example-org/docs-site.git/info/refs","reason":"forge_not_granted"}`
	askedReport    = `{"task":"41","host":"api.example.com","port":443,"method":"DELETE","path":"/items/1","rule":"staging","entry":"DELETE /items/*","reason":"needs_approval"}`
)

func TestAPromptTaskRefusedAHostAndAForgeReadProposesBothInOneSpecAndAnApplyGrantsBothToTheRun(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	v1 := a.startOwn("61")
	a.report(tk, "61", advisoryReport)
	a.report(tk, "61", docsReport)
	read, isErr := a.propose("61", nil)
	if want := "this task's stored prompt, task/61 v1, follows. To change it, call propose again with why, target task_spec and edits, each a key and its whole new value as YAML, such as edits: [{\"key\": \"permissions.hosts\", \"value\": \"[api.example.com]\"}]. Give text only to rewrite the whole document.\n```yaml\n" + v1 + "```\n"; isErr || !strings.HasSuffix(read, want) {
		t.Fatalf("error %v, the read:\n%s", isErr, read)
	}
	v2 := strings.Replace(withDocs(t, v1), "permissions:\n", "permissions:\n  hosts: ["+advisoryHost+"]\n", 1)
	text, isErr := a.propose("61", map[string]any{"why": "Read the advisories and the docs", "target": "task_spec", "text": v2})
	if isErr || !strings.HasPrefix(text, "Proposed a change to this task's stored prompt over v1. ") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	asks := a.taskSpecAsks("61")
	if len(asks) != 1 || asks[0].TaskSpec == nil || asks[0].TaskSpec.Text != v2 {
		t.Fatalf("asks %+v, want one proposal holding the host and the forge line", asks)
	}
	a.answerAsk("61", asks[0].ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	line := a.storedAsk("61", asks[0].ID).AnswerLine()
	if !strings.Contains(line, "Adds host "+advisoryHost) || !strings.Contains(line, "example-org/docs-site") {
		t.Errorf("the agent is told %q, want the host and the repository it now reaches", line)
	}
	if got := rulesFor(a.boxPolicy(tk, "61"), advisoryHost); len(got) != 1 {
		t.Errorf("after the Apply %s rules %+v, want one", advisoryHost, got)
	}
	if a.loadTask("61").Grant(docsSite) == nil {
		t.Error("after the Apply the running task holds no grant on docs-site")
	}
}

func TestARefusedHostOffersNoAllowForThisTaskAndRefusesOne(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, ">This repository<")
	page.lacks(t, `"action":"allow_task"`, ">Always<")
	a.decideOn("41", 0, "allow_task").has(t, http.StatusConflict)
	a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), "")).lacks(t, "fonts.example.com")
}

func TestAProposeCallInTheOlderShapeStillProposes(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	text, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)})
	if isErr || !strings.HasPrefix(text, "Proposed a change to this task's stored prompt over v1. ") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if asks := a.taskSpecAsks("61"); len(asks) != 1 || asks[0].TaskSpec == nil || asks[0].TaskSpec.Text != withDocs(t, v1) {
		t.Fatalf("asks %+v", asks)
	}
	both := map[string]any{"why": "Both", "target": "task_spec", "text": v1 + "# more\n", "task_spec": v1}
	if text, isErr := a.propose("61", both); !isErr || !strings.Contains(text, "give one target") {
		t.Errorf("both shapes at once: error %v, text %q", isErr, text)
	}
}
