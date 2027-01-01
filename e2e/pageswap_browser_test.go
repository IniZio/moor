//go:build browser

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// swapFront is a front for the portal that counts the live streams a browser holds open and the pages it asks for, and
// can spoil the next answer to one address.
type swapFront struct {
	url     string
	streams *liveStreams
	db      *store.Store
	mu      sync.Mutex
	asked   map[string]int
	spoiled map[string]string
	ab      func(args ...string) string
}

func (f *swapFront) spoil(uri, how string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spoiled[uri] = how
}

func (f *swapFront) times(uri string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[uri]
}

func (f *swapFront) take(uri string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked[uri]++
	how := f.spoiled[uri]
	delete(f.spoiled, uri)
	return how
}

// openStreams is every live stream the browser holds, by path.
func (f *swapFront) openStreams() string {
	f.streams.mu.Lock()
	defer f.streams.mu.Unlock()
	var open []string
	for path, n := range f.streams.open {
		for range n {
			open = append(open, path)
		}
	}
	return strings.Join(open, ",")
}

func startSwapFront(t *testing.T) *swapFront {
	t.Helper()
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	db, err := store.Open(context.Background(), pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	f := &swapFront{streams: &liveStreams{open: map[string]int{}}, db: db, asked: map[string]int{}, spoiled: map[string]string{}}
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: pt.addr})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(userHeader, "Mia")
		r.Header.Del("Accept-Encoding")
		if strings.HasSuffix(r.URL.Path, "/events") {
			f.streams.track(r.URL.Path, 1)
			defer f.streams.track(r.URL.Path, -1)
			rp.ServeHTTP(w, r)
			return
		}
		switch f.take(r.URL.RequestURI()) {
		case "error":
			http.Error(w, "the portal broke", http.StatusInternalServerError)
		case "bare":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<!DOCTYPE html><title>Bare</title><p>A page without the frame.</p>")
		case "cut":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_, _ = conn.Write([]byte("not http\r\n\r\n"))
				_ = conn.Close()
			}
		case "build":
			rec := httptest.NewRecorder()
			rp.ServeHTTP(rec, r)
			body := bytes.Replace(rec.Body.Bytes(), []byte(`name="moor-build" content="`), []byte(`name="moor-build" content="newer-`), 1)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.Header().Del("Content-Length")
			w.WriteHeader(rec.Code)
			_, _ = w.Write(body)
		default:
			rp.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	session := "swap-" + randHex(t, 4)
	f.ab = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	f.ab("set", "viewport", "1280", "800")
	return f
}

func (f *swapFront) addTask(t *testing.T, prompt string) domain.TaskID {
	t.Helper()
	ctx := context.Background()
	id, err := f.db.NextTaskID(ctx)
	must(t, err)
	_, err = task.New(f.db, clock{}, task.Config{}).StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: prompt, By: "Mia"})
	must(t, err)
	return id
}

// addDone puts n ended tasks in the Inbox, each with one note.
func (f *swapFront) addDone(t *testing.T, n int) {
	t.Helper()
	ctx := context.Background()
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	for i := range n {
		id := domain.TaskID(strconv.Itoa(800 + i))
		made := time.Date(2026, 11, 20, 12, 0, i, 0, time.UTC)
		tk := domain.Task{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Prompt of " + string(id), StartedBy: "Mia", State: domain.Done, CreatedAt: made, EndedAt: at, KeepUntil: at.Add(24 * time.Hour), LastSeq: 1}
		ev := domain.EventRow{Task: id, Seq: 1, At: made, Kind: domain.KindNote, Data: json.RawMessage(`{"text":"seeded"}`)}
		_, err := f.db.Save(ctx, domain.TaskWrite{Task: tk, Create: true, Events: []domain.EventRow{ev}})
		must(t, err)
	}
}

// page is what the browser shows: the address, the tab's title, the rail's current item, whether the window the test
// marked is still the one showing, and the heading of the pane.
const pageNow = `[location.pathname + location.search, document.title, document.querySelector("nav.os-sidebar a.os-sidebar-link[aria-current=page]")?.getAttribute("href") ?? "", window.kept ?? "loaded", document.querySelector(".os-breadcrumb-current")?.textContent ?? ""].join("|")`

// settled marks a page htmx has not settled yet, whose swapped-in links it has not bound: a click there loads in full.
const settled = `(document.querySelector(".htmx-added, .htmx-settling, .htmx-swapping, .htmx-request") ? "settling|" : "") + `

func (f *swapFront) shows(t *testing.T, want string) {
	t.Helper()
	var got string
	if !waitFor(10*time.Second, func() bool { got = evalString(t, f.ab, settled+pageNow); return got == want }) {
		t.Fatalf("the page reads %q, want %q", got, want)
	}
}

func (f *swapFront) streamsAre(t *testing.T, want string) {
	t.Helper()
	var got string
	if !waitFor(10*time.Second, func() bool { got = f.openStreams(); return got == want }) {
		t.Fatalf("the open live streams are %q, want %q", got, want)
	}
}

func (f *swapFront) rail(href string) {
	f.ab("click", `nav.os-sidebar a.os-sidebar-link[href="`+href+`"]`)
}

// A rail click swaps the page in place: the window stays, the address, the title and the rail's current item move, and
// the page keeps exactly its own live stream.
func TestARailClickSwapsThePageInPlaceWithItsOwnStream(t *testing.T) {
	f := startSwapFront(t)
	f.addTask(t, "Keep the list live")
	f.ab("open", f.url+"/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|loaded|Tasks")
	f.streamsAre(t, "/api/tasks/events")
	f.ab("eval", "window.kept = 'kept'")
	f.rail("/inbox")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.streamsAre(t, "/api/inbox/events")
	f.rail("/boxes")
	f.shows(t, "/boxes|Boxes|/boxes|kept|Boxes")
	f.streamsAre(t, "/api/boxes/events")
	f.rail("/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|kept|Tasks")
	f.streamsAre(t, "/api/tasks/events")
}

// Back and Forward walk the swapped pages, each showing its own content and stream, and Back onto a task page asks the
// portal for it again.
func TestBackAndForwardWalkTheSwappedPagesAndBackAsksForATaskPageAgain(t *testing.T) {
	f := startSwapFront(t)
	id := f.addTask(t, "Walk the history")
	run := "/tasks/" + string(id)
	f.ab("open", f.url+"/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|loaded|Tasks")
	f.ab("eval", "window.kept = 'kept'")
	f.rail("/inbox")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.rail("/boxes")
	f.shows(t, "/boxes|Boxes|/boxes|kept|Boxes")
	f.ab("back")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.streamsAre(t, "/api/inbox/events")
	f.ab("back")
	f.shows(t, "/tasks|Tasks|/tasks|kept|Tasks")
	f.streamsAre(t, "/api/tasks/events")
	f.ab("forward")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.streamsAre(t, "/api/inbox/events")

	f.rail("/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|kept|Tasks")
	f.ab("click", `#main a[href="`+run+`"]`)
	eventually(t, 10*time.Second, "the task page", func() bool {
		return evalString(t, f.ab, "location.pathname + '|' + (window.kept ?? 'loaded')") == run+"|kept"
	})
	f.streamsAre(t, "/api"+run+"/events")
	asked := f.times(run)
	f.rail("/inbox")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.streamsAre(t, "/api/inbox/events")
	f.ab("back")
	eventually(t, 10*time.Second, "the task page back", func() bool {
		return evalString(t, f.ab, "location.pathname + '|' + (window.kept ?? 'loaded') + '|' + !!document.getElementById('run')") == run+"|kept|true"
	})
	f.streamsAre(t, "/api"+run+"/events")
	if got := f.times(run); got != asked+1 {
		t.Fatalf("Back onto the task page asked for it %d times, want once", got-asked)
	}
}

// A page the swap cannot take loads in full: an error, a page without the frame, a failed request, or a page of a newer
// build, whose scripts the window does not hold. A good page before each swaps in place.
func TestAPageTheSwapCannotTakeLoadsInFull(t *testing.T) {
	f := startSwapFront(t)
	f.ab("open", f.url+"/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|loaded|Tasks")
	link := func(href string) {
		f.ab("eval", `(() => { const a = document.createElement("a"); a.id = "go"; a.href = `+strconv.Quote(href)+`; a.textContent = "go"; document.querySelector(".os-page, #main").prepend(a); htmx.process(a); return 0; })()`)
		f.ab("click", "#go")
	}
	for _, how := range []string{"error", "bare", "cut", "build"} {
		t.Run(how, func(t *testing.T) {
			f.ab("eval", "window.kept = 'kept'")
			link("/boxes?good=" + how)
			f.shows(t, "/boxes?good="+how+"|Boxes|/boxes|kept|Boxes")
			f.spoil("/inbox?bad="+how, how)
			link("/inbox?bad=" + how)
			f.shows(t, "/inbox?bad="+how+"|Inbox|/inbox|loaded|Inbox")
		})
	}
}

// A swapped-in page's behaviours bind, and the page it replaced lets go of its own: the Inbox keys walk its rows, and
// once Tasks replaces it, j does nothing.
func TestASwappedInPageBindsItsBehavioursAndTheOldPageLetsGo(t *testing.T) {
	f := startSwapFront(t)
	f.addDone(t, 3)
	f.ab("open", f.url+"/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|loaded|Tasks")
	f.ab("eval", "window.kept = 'kept'")
	f.rail("/inbox")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.ab("wait", "#inbox-list a[data-row]")
	second := evalString(t, f.ab, `new URL(document.querySelectorAll("#inbox-list a[data-row]")[1].href).searchParams.get("item")`)
	f.ab("click", "#inbox-list a[data-row]")
	f.ab("press", "j")
	eventually(t, 10*time.Second, "j opening the second row", func() bool {
		return evalString(t, f.ab, `(document.querySelector("#inbox-detail .os-list-detail-body")?.dataset.item ?? "") + "|" + (window.kept ?? "loaded")`) == second+"|kept"
	})
	f.rail("/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|kept|Tasks")
	if got := f.ab("eval", `(() => { const e = new KeyboardEvent("keydown", { key: "j", bubbles: true, cancelable: true }); document.body.dispatchEvent(e); return e.defaultPrevented; })()`); got != "false" {
		t.Fatalf("j on Tasks was taken by a behaviour of the Inbox it replaced: defaultPrevented %s", got)
	}
}

// Back to a page puts its scroller where the person left it: the pane of the task list, and the Inbox's list.
func TestBackPutsThePageScrollerWhereItWasLeft(t *testing.T) {
	f := startSwapFront(t)
	f.addDone(t, 60)
	for i := range 40 {
		f.addTask(t, fmt.Sprintf("Fill the list %d", i))
	}
	f.ab("open", f.url+"/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|loaded|Tasks")
	f.ab("eval", "window.kept = 'kept'")
	const pane = `document.querySelector(".os-app-shell-main")`
	f.ab("eval", pane+".scrollTop = 300")
	f.rail("/inbox")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	f.ab("back")
	f.shows(t, "/tasks|Tasks|/tasks|kept|Tasks")
	eventually(t, 5*time.Second, "the task list's pane back at 300", func() bool { return f.ab("eval", pane+".scrollTop") == "300" })

	f.rail("/inbox")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	const list = `[...document.querySelectorAll("#inbox-list, #inbox-list *")].map((e) => e.parentElement).find((e) => e.scrollHeight > e.clientHeight + 100 && getComputedStyle(e).overflowY !== "visible")`
	f.ab("eval", list+".scrollTop = 250")
	f.rail("/tasks")
	f.shows(t, "/tasks|Tasks|/tasks|kept|Tasks")
	f.ab("back")
	f.shows(t, "/inbox|Inbox|/inbox|kept|Inbox")
	eventually(t, 5*time.Second, "the Inbox list back at 250", func() bool { return f.ab("eval", list+".scrollTop") == "250" })
}
