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
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// When the task list's live stream is refused, a person reads once that moor stopped sending live updates. After they
// dismiss it, the next retries are refused too and the toast does not come back. A signed-out toast links the sign-in
// back to the page.
func TestTheLiveStoppedToastComesOnceAndStaysDismissedWhileTheStreamKeepsFailing(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ctx := context.Background()
	db, err := store.Open(ctx, pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	id, err := db.NextTaskID(ctx)
	must(t, err)
	_, err = task.New(db, clock{}, task.Config{}).StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Keep the list live", By: "Mia"})
	must(t, err)

	var refused atomic.Int32
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: pt.addr})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tasks/events" {
			refused.Add(1)
			http.Error(w, "signed out", http.StatusUnauthorized)
			return
		}
		r.Header.Set(userHeader, "Mia")
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	session := "livetoast-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	toasts := func() string { return ab("get", "count", "#notes [data-failed-text]") }

	ab("set", "viewport", "1280", "800")
	ab("open", front.URL+"/tasks")
	eventually(t, 30*time.Second, "the toast that moor stopped sending live updates", func() bool { return toasts() == "1" })
	if got := ab("get", "text", "#notes [data-failed-text]"); !strings.HasPrefix(got, "moor stopped sending live updates") {
		t.Fatalf("the toast says %q", got)
	}
	ab("click", "#notes .os-toast-close")
	eventually(t, 5*time.Second, "the toast dismissed", func() bool { return toasts() == "0" })

	dismissed := refused.Load()
	eventually(t, 30*time.Second, "three more refused retries", func() bool {
		if n := toasts(); n != "0" {
			t.Fatalf("the toast came back after %d retries, %s shown", refused.Load()-dismissed, n)
		}
		return refused.Load() >= dismissed+3
	})

	ab("eval", "document.dispatchEvent(new CustomEvent('moor:failed', { detail: { status: 401 } }))")
	if got, want := ab("get", "attr", "#notes [data-failed-signin]", "href"), "/signin/start?return=%2Ftasks"; got != want {
		t.Fatalf("the signed-out toast links the sign-in to %q, want %q", got, want)
	}
}
