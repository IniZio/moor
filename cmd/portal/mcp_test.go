package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// toolCall is one MCP tools/call of a task's tool, as the harness sends it, with token as the bearer.
func toolCall(id, token, tool string) req {
	r := req{
		method: http.MethodPost, path: "/internal/tasks/" + id + "/mcp", json: true,
		body:    `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":{}}}`,
		headers: map[string]string{"Accept": "application/json, text/event-stream"},
	}
	if token != "" {
		r.headers["Authorization"] = "Bearer " + token
	}
	return r
}

// toolText is the text a tool result shows the model, and whether it is marked an error. The result streams, as the
// data of one event.
func toolText(t *testing.T, got reply) (string, bool) {
	t.Helper()
	var data string
	for _, l := range strings.Split(got.body, "\n") {
		if d, ok := strings.CutPrefix(l, "data: "); ok {
			data = d
		}
	}
	var msg struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type, Text string
			} `json:"content"`
		} `json:"result"`
	}
	if got.code != http.StatusOK || !strings.HasPrefix(got.header.Get("Content-Type"), "text/event-stream") || json.Unmarshal([]byte(data), &msg) != nil || len(msg.Result.Content) != 1 || msg.Result.Content[0].Type != "text" {
		t.Fatalf("status %d: %s", got.code, got.body)
	}
	return msg.Result.Content[0].Text, msg.Result.IsError
}

func TestTheRefusedToolListsItsOwnTasksRefusalsOnePerLine(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(seeded("43", 2, domain.Running, "Mia"))
	report := func(task string, body string) {
		a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint(domain.TaskID(task), domain.BoxProxy), body)).has(t, http.StatusNoContent)
	}
	report("41", `{"task":"41","host":"registry.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`)
	report("41", `{"task":"41","host":"registry.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`)
	report("41", `{"task":"41","host":"fonts.example.com","port":443,"method":"GET","path":"/css","entry":"GET /css","reason":"host_not_allowed"}`)
	report("43", `{"task":"43","host":"other.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`)

	text, isError := toolText(t, a.do(toolCall("41", a.taskToken("41"), "refused")))
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if isError || len(lines) != 2 || strings.Contains(text, "other.example.com") {
		t.Fatalf("error %v, text:\n%s", isError, text)
	}
	if !strings.HasPrefix(lines[0], "registry.example.com:443\tCONNECT\thost not allowed\t2\t20") || !strings.HasPrefix(lines[1], "fonts.example.com:443\tGET /css\thost not allowed\t1\t20") {
		t.Errorf("lines %q", lines)
	}
	if !strings.HasSuffix(lines[0], "Z\thost\tregistry.example.com") || !strings.HasSuffix(lines[1], "Z\thost\tfonts.example.com") {
		t.Errorf("lines %q, want each to end with its resource and the grant it lacks", lines)
	}
}

func TestTheRefusedToolSaysNothingWasRefusedAndCutsALongListWithACount(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	if text, _ := toolText(t, a.do(toolCall("41", a.taskToken("41"), "refused"))); text != "no refused requests so far\n" {
		t.Errorf("an empty list reads %q", text)
	}
	for i := range 103 {
		a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("41", domain.BoxProxy),
			fmt.Sprintf(`{"task":"41","host":"h%d.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`, i))).has(t, http.StatusNoContent)
	}
	text, _ := toolText(t, a.do(toolCall("41", a.taskToken("41"), "refused")))
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != 101 || !strings.HasPrefix(lines[0], "h0.example.com:443") || lines[100] != "and 3 more refused requests: the task's Run page lists every one" {
		t.Errorf("%d lines, the first %q, the last %q", len(lines), lines[0], lines[len(lines)-1])
	}
}

func TestOnlyTheTasksOwnTokenReachesItsTools(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	session := toolCall("41", "", "refused")
	session.person = "Mia"
	for name, r := range map[string]req{
		"no token":                  toolCall("41", "", "refused"),
		"a person's own session":    session,
		"a made-up token":           toolCall("41", "task.AAAA", "refused"),
		"the desk proxy's token":    toolCall("41", tk.mint("41", domain.DeskProxy), "refused"),
		"the Box proxy's token":     toolCall("41", tk.mint("41", domain.BoxProxy), "refused"),
		"another task's task token": toolCall("41", a.taskToken("43"), "refused"),
	} {
		if got := a.do(r); got.code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401: %s", name, got.code, got.body)
		}
	}
}
