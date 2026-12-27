package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

// toolNotePortal is a portal served on a real address that its desk policy names, so a desk proxy reaches it as the
// task's desk does.
func toolNotePortal(t *testing.T) (*app, string) {
	t.Helper()
	var h atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.Load().(http.Handler).ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	a := newApp(t, func(c *config) { c.publicURL = srv.URL }).withRepos()
	h.Store(a.handler)
	return a, srv.URL
}

// postToolNote posts the launcher's tool note for task id through the task's proxy of kind, with the placeholder token
// the desk holds, as the launcher does, and gives the status the agent's side sees.
func postToolNote(t *testing.T, a *app, portal, id string, kind domain.ProxyKind, body string) int {
	t.Helper()
	ca, _, err := proxy.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg := proxy.Config{Portal: portal, Task: id, Token: newTokens(a.key).mint(domain.TaskID(id), kind), Pass: "pw", Poll: domain.PolicyPoll, CA: ca}
	if kind == domain.DeskProxy {
		cfg.TaskToken = a.taskToken(id)
	}
	p := proxy.New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { p.Run(ctx); close(ran) }()
	srv := httptest.NewServer(p)
	defer func() { cancel(); srv.Close(); <-ran }()
	select {
	case <-p.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the proxy read no policy")
	}
	u, _ := url.Parse(srv.URL)
	u.User = url.UserPassword("x", "pw")
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u)}}
	req, err := http.NewRequest(http.MethodPost, portal+"/internal/tasks/"+id+"/tool-not-started", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer moor-placeholder-task")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("post the note: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// The launcher's note goes out through the desk proxy, which puts the task's token on it: the task gets the note. The
// same post through the Box's proxy is refused and leaves none, since only the desk proxy holds the token.
func TestTheToolNoteThroughTheDeskProxyIsKeptAndThroughTheBoxProxyIsRefused(t *testing.T) {
	t.Parallel()
	a, portal := toolNotePortal(t)
	id := runningPlain(t, a, "")
	const body = `{"name": "wiki", "error": "bash: line 1: openwiki: command not found"}`
	if code := postToolNote(t, a, portal, id, domain.BoxProxy, body); code < 400 {
		t.Errorf("the Box proxy's post got %d, want it refused", code)
	}
	if got := notesOfApp(t, a, id); len(got) != 0 {
		t.Fatalf("notes %q after the Box proxy's post, want none", got)
	}
	if code := postToolNote(t, a, portal, id, domain.DeskProxy, body); code != http.StatusNoContent {
		t.Fatalf("the desk proxy's post got %d, want %d", code, http.StatusNoContent)
	}
	want := "tool not started: The declared tool wiki did not start: bash: line 1: openwiki: command not found. The agent runs without it."
	if got := notesOfApp(t, a, id); len(got) != 1 || got[0] != want {
		t.Errorf("notes %q, want %q", got, want)
	}
}

// The first line of a program's error is untrusted: the task page shows it as text, cut short, never as markup.
func TestTheToolNoteOnTheTaskPageIsEscapedTextCutShort(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	why := "<img src=x onerror=alert(1)>" + strings.Repeat("y", 2000)
	a.do(toolReq(id, a.taskToken(id), `{"name": "wiki", "error": "`+why+`"}`)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/"+id))
	page.has(t, http.StatusOK, "The declared tool wiki did not start: &lt;img src=x onerror=alert(1)&gt;")
	page.lacks(t, "<img src=x", strings.Repeat("y", 400))
}
