package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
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
	r := reachApp(t)
	mia, reader := r.as(ana), r.as(ben)
	svc := r.as(ana).mint("nightly")
	ask := r.proposedSpec("21", "s1", "Allow fonts.example.com", specFonts)
	n := strconv.FormatInt(ask.ID, 10)
	answer := map[string]any{"task": "21", "ask": ask.ID, "answer": "Apply"}

	r.says(svc, "ask_answer", answer, true, "ask "+n+" of 21: transition refused: "+decidedByPerson+"\n")
	if _, err := r.store().LatestRepoSpec(context.Background(), shopWeb); err == nil {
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
	if spec, err := r.store().LatestRepoSpec(context.Background(), shopWeb); err != nil || spec.N != 1 || spec.Text != specFonts {
		t.Errorf("repo spec %+v (%v), want the proposal applied as v1", spec, err)
	}
}

func TestATaskThatIsNotSeenIsNotFoundToThePersonsAskTools(t *testing.T) {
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
