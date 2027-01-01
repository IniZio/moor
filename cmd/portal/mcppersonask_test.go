package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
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

// decideElsewhere is what ask_answer says to an Apply or a Drop: a proposal is decided on the page, not by a tool.
const decideElsewhere = "ask_answer applies and drops no proposal: open the task's page or the Inbox to apply or drop it\n"

func TestAskAnswerAppliesAndDropsNoProposalAndLeavesItWaiting(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	mia, reader := r.as(ana), r.as(ben)
	svc := r.as(ana).mint("nightly")
	ask := r.proposedSpec("21", "Allow fonts.example.com", specFonts)
	n := strconv.FormatInt(ask.ID, 10)
	for _, answer := range []string{"Apply", "Drop"} {
		args := map[string]any{"task": "21", "ask": ask.ID, "answer": answer}
		r.says(svc, "ask_answer", args, true, decideElsewhere)
		r.says(mia.session(), "ask_answer", args, true, decideElsewhere)
		r.says(reader.session(), "ask_answer", args, true, readBen+"\n")
	}
	if _, err := r.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb)); err == nil {
		t.Error("ask_answer saved a repo spec proposal")
	}
	if got := r.storedAsk("21", ask.ID); got.Answered {
		t.Errorf("the stored ask %+v, want it still waiting", got)
	}
	r.says(mia.session(), "ask_list", map[string]any{"task": "21"}, false,
		"ask "+n+"\tproposal\topen\n> Allow fonts.example.com\noptions: \"Apply\" | \"Drop\"\n")
	r.says(reader.session(), "task_steer", map[string]any{"task": "21", "text": "go"}, true, readBen+"\n")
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
