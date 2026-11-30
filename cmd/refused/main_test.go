package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

type seen struct {
	mu    sync.Mutex
	auth  []string
	paths []string
}

func (s *seen) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.paths)
}

// portal answers each call with the next status, and the last one for every call after. A 200 carries list.
func portal(t *testing.T, list wire.RefusedList, statuses ...int) (*httptest.Server, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auth, s.paths = append(s.auth, r.Header.Get("Authorization")), append(s.paths, r.Method+" "+r.URL.Path)
		status := statuses[min(len(s.paths), len(statuses))-1]
		s.mu.Unlock()
		if status != http.StatusOK {
			http.Error(w, "refused "+http.StatusText(status), status)
			return
		}
		_ = json.NewEncoder(w).Encode(list)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

func env(srv *httptest.Server) func(string) string {
	vars := map[string]string{"MOOR_PORTAL": srv.URL, "MOOR_TASK": "7", "MOOR_TASK_TOKEN": "task.secret"}
	return func(k string) string { return vars[k] }
}

func at(minute int) time.Time { return time.Date(2026, 11, 30, 9, minute, 0, 0, time.UTC) }

func TestRefusedPrintsEachRefusedRequestOnItsOwnLine(t *testing.T) {
	srv, s := portal(t, wire.RefusedList{Refused: []wire.RefusedRequest{
		{Host: "registry.example.com", Port: 443, Method: "CONNECT", Reason: "host not allowed", Count: 14, LastAt: at(3)},
		{Host: "fonts.example.com", Port: 8080, Method: "GET", Path: "/css", Reason: "request not allowed under rule shop", Count: 1, LastAt: at(5)},
	}}, http.StatusOK)
	var out, errw bytes.Buffer
	if code := run(nil, env(srv), &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if s.paths[0] != "GET /internal/tasks/7/refused" || s.auth[0] != "Bearer task.secret" {
		t.Errorf("the call was %v %v", s.paths, s.auth)
	}
	want := "registry.example.com:443\tCONNECT\thost not allowed\t14\t2026-11-30T09:03:00Z\n" +
		"fonts.example.com:8080\tGET /css\trequest not allowed under rule shop\t1\t2026-11-30T09:05:00Z\n"
	if out.String() != want {
		t.Errorf("output %q, want %q", out.String(), want)
	}
}

func TestNothingRefusedSaysSoInsteadOfPrintingNothing(t *testing.T) {
	srv, _ := portal(t, wire.RefusedList{}, http.StatusOK)
	var out, errw bytes.Buffer
	if code := run(nil, env(srv), &out, &errw); code != 0 || out.String() != "no refused requests so far\n" {
		t.Fatalf("exit %d, output %q, stderr %q", code, out.String(), errw.String())
	}
}

func TestARetryAfterAServerErrorReadsTheListAgain(t *testing.T) {
	srv, s := portal(t, wire.RefusedList{Refused: []wire.RefusedRequest{{Host: "a.example.com", Port: 443, Method: "CONNECT", Reason: "host not allowed", Count: 1, LastAt: at(1)}}},
		http.StatusBadGateway, http.StatusOK)
	var out, errw bytes.Buffer
	if code := run(nil, env(srv), &out, &errw); code != 0 || s.count() != 2 || !strings.Contains(out.String(), "a.example.com:443") {
		t.Fatalf("exit %d, %d calls, output %q, stderr %q", code, s.count(), out.String(), errw.String())
	}
}

func TestARefusalIsNotRetriedAndSaysWhy(t *testing.T) {
	srv, s := portal(t, wire.RefusedList{}, http.StatusUnauthorized)
	var out, errw bytes.Buffer
	if code := run(nil, env(srv), &out, &errw); code != 1 || out.Len() != 0 {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
	if s.count() != 1 || !strings.Contains(errw.String(), "401") || !strings.Contains(errw.String(), "refused Unauthorized") {
		t.Fatalf("%d calls, stderr %q", s.count(), errw.String())
	}
}

func TestWhatIsMissingIsSaidAndNothingIsSent(t *testing.T) {
	srv, s := portal(t, wire.RefusedList{}, http.StatusOK)
	for name, c := range map[string]struct {
		args []string
		env  func(string) string
		want string
	}{
		"an argument": {[]string{"now"}, env(srv), "usage"},
		"no token":    {nil, func(k string) string { return map[string]string{"MOOR_PORTAL": srv.URL, "MOOR_TASK": "7"}[k] }, "MOOR_TASK_TOKEN"},
		"no portal":   {nil, func(k string) string { return map[string]string{"MOOR_TASK": "7", "MOOR_TASK_TOKEN": "t"}[k] }, "MOOR_PORTAL"},
	} {
		var out, errw bytes.Buffer
		if code := run(c.args, c.env, &out, &errw); code != 2 || !strings.Contains(errw.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q, want it to say %q", name, code, errw.String(), c.want)
		}
	}
	if s.count() != 0 {
		t.Errorf("%d calls were sent", s.count())
	}
}
