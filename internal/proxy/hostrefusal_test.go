package proxy_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// proposeOwn is the last of the four lines for a task whose policy names no saved spec.
const proposeOwn = "Propose that line as a change to this task's spec with the propose tool: call it with no arguments to read the spec, " +
	"then again with why and the whole spec with that line as task_spec. List every refusal in this task: the refused tool\n"

func TestARefusedHTTPSTunnelFinishesTLSAndAnswersEachRequestWithTheFourLines(t *testing.T) {
	g := newRig(t, policy(1))
	resp, body := do(t, g.client, "GET", "https://unlisted.example/a?q=1", nil)
	want := "moor refused GET https://unlisted.example/a\n" +
		"host unlisted.example: no task, repository or org rule allows GET /a on it\n" +
		"Narrowest line: task spec permissions.hosts: [unlisted.example]\n" + proposeOwn
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "host_not_allowed" || body != want {
		t.Fatalf("a tunnel to an unlisted host on 443: %s, reason %q:\n%s\nwant the four lines:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	time.Sleep(100 * time.Millisecond)
	got := g.portal.reports()
	if r := (wire.BlockedReport{Task: "7", Host: "unlisted.example", Port: 443, Method: "GET", Path: "/a", Entry: "GET /a", Reason: "host_not_allowed"}); len(got) != 1 || got[0] != r {
		t.Fatalf("reports %+v, want only %+v", got, r)
	}
}
