package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A message the stand-in hears before it is given its script still meets the script's wait for it, as an agent acts on
// what it was told before it got to it. A test that writes the script and then speaks races the stand-in's look for
// /desk/go, so this one speaks first.
func TestTheStandinsWaitIsMetByAMessageItHeardBeforeItsScript(t *testing.T) {
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	desk := l.name("desk")
	deskWrite(t, desk, "/desk/page.html", "<h1>Test added</h1>")
	deskWrite(t, desk, "/desk/script", "wait also add a test\npublish /desk/page.html Done.\n")
	b, _ := json.Marshal(map[string]string{"text": "also add a test"})
	post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
	standinWait(t, desk, 2*time.Minute, "the stand-in hears the message before its script", func() bool {
		out, _ := runCmd("docker", "exec", desk, "cat", "/desk/heard.log")
		return strings.Contains(out, "also add a test")
	})
	deskWrite(t, desk, "/desk/go", "")
	standinWait(t, desk, 2*time.Minute, "the task done on its publish", taskIs(t, l.db, l.id, domain.Done))
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}
