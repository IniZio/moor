package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// personCall is one MCP tools/call of a person's own agent on /mcp, with token as its bearer.
func personCall(token, tool string, args map[string]any) req {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	return req{
		method: http.MethodPost, path: "/mcp", json: true, body: string(body),
		headers: map[string]string{"Accept": "application/json, text/event-stream", "Authorization": "Bearer " + token},
	}
}

// session is the bearer a person's agent sends: the id of the session the browser holds.
func (b *browser) session() string {
	b.t.Helper()
	c, ok := b.cookies["__Host-moor_session"]
	if !ok {
		b.t.Fatal("no session cookie")
	}
	return c.Value
}

// says calls tool with args as the bearer's agent and reports a call whose answer is not text, or an error, as told.
func (r *reachRig) says(token, tool string, args map[string]any, isErr bool, want string) {
	r.t.Helper()
	if text, got := toolText(r.t, r.do(personCall(token, tool, args))); got != isErr || text != want {
		r.t.Errorf("%s: error %v, %q, want error %v, %q", tool, got, text, isErr, want)
	}
}

func TestAPersonsAgentDecidesAProposalOnlyAsThePersonAndALesserOneIsRefusedAsOnThePage(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	mia, reader := r.as(ana), r.as(ben)
	svc := r.as(ana).mint("nightly")
	ask := r.proposedSpec("21", "Allow fonts.example.com", specFonts)
	n := strconv.FormatInt(ask.ID, 10)
	answer := map[string]any{"task": "21", "ask": ask.ID, "answer": "Apply"}

	r.says(svc, "ask_answer", answer, true, "ask "+n+" of 21: transition refused: "+decidedByPerson+"\n")
	if _, err := r.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb)); err == nil {
		t.Fatal("a service token applied a repo spec proposal")
	}
	r.says(reader.session(), "ask_answer", answer, true, readBen+"\n")
	r.says(reader.session(), "task_steer", map[string]any{"task": "21", "text": "go"}, true, readBen+"\n")
	r.says(mia.session(), "ask_list", map[string]any{"task": "21"}, false,
		"ask "+n+"\tproposal\topen\n> Allow fonts.example.com\noptions: \"Apply\" | \"Drop\"\n")
	text, isErr := toolText(t, r.do(personCall(mia.session(), "ask_answer", answer)))
	if head := "ask " + n + " answered: Apply\n"; isErr || !strings.HasPrefix(text, head) {
		t.Errorf("a person applies: error %v, %q, want it to start %q", isErr, text, head)
	}
	if spec, err := r.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb)); err != nil || spec.N != 1 || spec.Text != specFonts {
		t.Errorf("repo spec %+v (%v), want the proposal applied as v1", spec, err)
	}
}

func TestATaskThatIsNotSeenIsNotFoundToThePersonsAskTools(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	mia := r.as(ana)
	for tool, args := range map[string]map[string]any{
		"ask_list":   {"task": "24"},
		"ask_answer": {"task": "24", "ask": 1, "answer": "x"},
		"task_steer": {"task": "24", "text": "go"},
	} {
		r.says(mia.session(), tool, args, true, "task 24 not found\n")
	}
}

// docsAsk is the Apply of the ask proposeDocs made, for a person's agent.
func docsAsk(path string) map[string]any {
	n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(path, "/api/tasks/61/asks/"), "/answer"), 10, 64)
	return map[string]any{"task": "61", "ask": n, "answer": "Apply"}
}

func TestAPersonsAgentAppliesOnlyWhatThePersonReaches(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, c := r.as(ana), r.as(cy)
	answer := docsAsk(r.proposeDocs(a))
	n := strconv.FormatInt(answer["ask"].(int64), 10)
	r.says(a.session(), "ask_answer", answer, true, "transition refused: This change grants read on example-org/docs-site, which you cannot grant: "+
		"example-org/docs-site is not among the repositories you reach through the app.\n")
	if got := r.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Fatalf("a refused Apply moved the task to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
	if text, isErr := toolText(t, r.do(personCall(c.session(), "ask_answer", answer))); isErr || !strings.HasPrefix(text, "ask "+n+" answered: Apply\n") {
		t.Errorf("cy applies: error %v, %q", isErr, text)
	}
	if got := r.loadTask("61"); got.SpecVersion != 2 || !slices.Equal(got.Grant(docsSite), []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("after cy's Apply the task is at spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
}

func TestAPersonsAgentAppliesNothingToATaskThatEnded(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	c := r.as(cy)
	answer := docsAsk(r.proposeDocs(c))
	if _, err := r.service().Cancel(context.Background(), "61"); err != nil {
		t.Fatal(err)
	}
	n := strconv.FormatInt(answer["ask"].(int64), 10)
	r.says(c.session(), "ask_answer", answer, true, "ask "+n+" of 61: transition refused: task 61 is cancelled, so its stored prompt takes no change from this proposal\n")
	if got := r.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Errorf("an Apply after the task ended moved it to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
}
