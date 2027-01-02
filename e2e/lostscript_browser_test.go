//go:build browser

package e2e

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// scriptLoser is a front that answers 503 for the first misses requests of one path, and counts what it sent.
type scriptLoser struct {
	mu     sync.Mutex
	path   string
	misses int
	pages  int
	sent   int
}

func (l *scriptLoser) lose(path string, misses int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.path, l.misses, l.pages, l.sent = path, misses, 0, 0
}

func (l *scriptLoser) drops(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch path {
	case "/tasks":
		l.pages++
	case l.path:
		if l.misses > 0 {
			l.misses--
			return true
		}
		l.sent++
	}
	return false
}

func (l *scriptLoser) counts() (pages, sent int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pages, l.sent
}

// redrawOverShell redraws an element that holds a live child, as a page redraws the parts around an open shell, and
// says whether the child is still there. A page with no htmx has no redraw.
const redrawOverShell = `(() => {
  const host = document.createElement('div');
  host.innerHTML = '<div id="shell" data-own-dom></div>';
  document.body.append(host);
  const live = document.createElement('b');
  host.firstElementChild.append(live);
  window.htmx?.swap(host, '<div id="shell" data-own-dom></div>', { swapStyle: 'morph:innerHTML' }, { contextElement: host });
  return String(live.isConnected);
})()`

// allArrived says the page finished loading and asked for no further load.
const allArrived = `String(document.readyState === "complete" && sessionStorage.getItem("moor-lost-script") === null)`

var headScript = regexp.MustCompile(`<script src="([^"]+)"`)

// A page whose network drops one head script loads again and gets it. When the script never comes, the page loads
// again three times, not for ever, and its redraws still leave an open shell alone.
func TestAPageThatLostAScriptKeepsAnOpenShellThroughARedraw(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	loser := &scriptLoser{}
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: pt.addr})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loser.drops(r.URL.Path) {
			http.Error(w, "lost", http.StatusServiceUnavailable)
			return
		}
		r.Header.Set(userHeader, "Mia")
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	ab := agentBrowser(t, "lostscript-"+randHex(t, 4))
	ab("open", front.URL+"/tasks")
	head, _, _ := strings.Cut(evalString(t, ab, `document.documentElement.outerHTML`), "</head>")
	scripts := headScript.FindAllStringSubmatch(head, -1)
	if len(scripts) < 2 {
		t.Fatalf("the page's head names %d scripts", len(scripts))
	}
	for _, s := range scripts {
		for _, c := range []struct {
			name          string
			misses, loads int
		}{{"once", 1, 2}, {"always", 1000, 4}} {
			t.Run(s[1]+" lost "+c.name, func(t *testing.T) {
				loser.lose(s[1], c.misses)
				ab("open", front.URL+"/tasks")
				loaded := waitFor(10*time.Second, func() bool {
					pages, _ := loser.counts()
					return pages >= c.loads && evalString(t, ab, allArrived) == "true"
				})
				if got := evalString(t, ab, redrawOverShell); got != "true" {
					t.Errorf("a redraw took the open shell off the page")
				}
				pages, sent := loser.counts()
				if !loaded {
					t.Errorf("the page loaded %d times and did not settle, want %d loads", pages, c.loads)
				}
				if arrived := sent > 0; arrived != (c.misses == 1) {
					t.Errorf("the script arrived: %v", arrived)
				}
			})
		}
	}
}
