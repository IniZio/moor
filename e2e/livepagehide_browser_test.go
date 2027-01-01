//go:build browser

package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// liveStreams is a front for the portal that counts the live streams a browser holds open, by path.
type liveStreams struct {
	mu   sync.Mutex
	open map[string]int
}

func (l *liveStreams) count(path string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open[path]
}

func (l *liveStreams) track(path string, delta int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open[path] += delta
}

// startLiveStreamFront runs a portal with one task, a front that counts its open list streams, and a browser session.
func startLiveStreamFront(t *testing.T) (front string, streams *liveStreams, addTask func(prompt string), ab func(args ...string) string) {
	t.Helper()
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ctx := context.Background()
	db, err := store.Open(ctx, pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	addTask = func(prompt string) {
		t.Helper()
		id, err := db.NextTaskID(ctx)
		must(t, err)
		_, err = task.New(db, clock{}, task.Config{}).StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: prompt, By: "Mia"})
		must(t, err)
	}
	addTask("Keep the list live")

	streams = &liveStreams{open: map[string]int{}}
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: pt.addr})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			streams.track(r.URL.Path, 1)
			defer streams.track(r.URL.Path, -1)
		}
		r.Header.Set(userHeader, "Mia")
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	session := "pagehide-" + randHex(t, 4)
	ab = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("set", "viewport", "1280", "800")
	return srv.URL, streams, addTask, ab
}

// A page that is left keeps its place in the browser for a minute, so Back is instant. Its live stream would keep a
// connection the whole minute, and over HTTP/1.1 six such pages leave no connection for the next page. A full load
// away from a live page closes its stream at once.
func TestALivePageClosesItsStreamWhenALoadLeavesIt(t *testing.T) {
	front, streams, _, ab := startLiveStreamFront(t)
	const tasks, inbox = "/api/tasks/events", "/api/inbox/events"
	ab("open", front+"/tasks")
	eventually(t, 15*time.Second, "the task list's live stream open", func() bool { return streams.count(tasks) == 1 })
	ab("open", front+"/inbox")
	eventually(t, 15*time.Second, "the Inbox's live stream open", func() bool { return streams.count(inbox) == 1 })
	eventually(t, 3*time.Second, "the task list's live stream closed after the load left it", func() bool { return streams.count(tasks) == 0 })
}

// Back to a page the browser kept brings its live stream back, and the list goes on updating.
func TestBackToALivePageOpensItsStreamAgainAndTheListUpdates(t *testing.T) {
	front, streams, addTask, ab := startLiveStreamFront(t)
	const tasks = "/api/tasks/events"
	ab("open", front+"/tasks")
	eventually(t, 15*time.Second, "the task list's live stream open", func() bool { return streams.count(tasks) == 1 })
	ab("eval", "window.samePage = 'yes'")
	ab("open", front+"/inbox")
	eventually(t, 3*time.Second, "the task list's live stream closed after the load left it", func() bool { return streams.count(tasks) == 0 })
	ab("back")
	ab("wait", "body")
	if got := ab("eval", "window.samePage"); got != `"yes"` {
		t.Fatalf("Back did not restore the kept page, samePage reads %s", got)
	}
	eventually(t, 15*time.Second, "the task list's live stream open again after Back", func() bool { return streams.count(tasks) == 1 })
	addTask("Show up without a reload")
	eventually(t, 15*time.Second, "the new task in the list", func() bool {
		return strings.Contains(ab("get", "text", "body"), "Show up without a reload")
	})
}
