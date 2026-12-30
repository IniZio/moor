package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/hostcheck"
)

// approvingPortal answers a host approval as approved after one pending poll, with the join credentials named, and
// takes the join. It keeps every request's path and body.
type approvingPortal struct {
	mu       sync.Mutex
	requests []string
	joins    []joinSeen
}

func (p *approvingPortal) serve(t *testing.T) string {
	t.Helper()
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.mu.Lock()
		defer p.mu.Unlock()
		seen, _ := json.Marshal(body)
		p.requests = append(p.requests, r.URL.Path+" "+string(seen))
		switch r.URL.Path {
		case "/signin/device":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code": "dev-1", "user_code": "BCDF-GHJK",
				"verification_uri": "https://portal.example.test/signin/device", "verification_uri_complete": "https://portal.example.test/signin/device?code=BCDF-GHJK",
				"interval": 0, "expires_in": 600,
			})
		case "/signin/device/token":
			if polls++; polls == 1 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "m-7", "token": "tok-7", "key": "runner.key", "args": imageFlags})
		case "/runner/join":
			raw, _ := json.Marshal(body)
			var j joinSeen
			_ = json.Unmarshal(raw, &j)
			p.joins = append(p.joins, j)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func fitHost(context.Context) hostcheck.Facts {
	return hostcheck.Facts{KVM: true, KVMOpen: true, Tun: true, TunOpen: true, Processors: 4, CPUFloor: 1, UserManager: true, Linger: true}
}

func TestJoinWithOnlyThePortalAsksForApprovalAndJoinsWithWhatItIsGiven(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	env := s.env()
	env.facts = fitHost
	if err := join(context.Background(), []string{"-portal", url, "-name", "box-1"}, env); err != nil {
		t.Fatalf("join: %v\n%s", err, s.out.String())
	}
	name := fmt.Sprintf("box-1 (%s, %d processors)", runtime.GOARCH, runtime.NumCPU())
	wantStart := `/signin/device {"for":"host","name":"` + name + `"}`
	if len(p.requests) < 4 || p.requests[0] != wantStart || !strings.HasPrefix(p.requests[1], "/signin/device/token") ||
		!strings.Contains(p.requests[2], `"for":"host"`) || !strings.HasPrefix(p.requests[3], "/runner/join") {
		t.Fatalf("requests %q", p.requests)
	}
	out := s.out.String()
	open := "Open https://portal.example.test/signin/device?code=BCDF-GHJK and approve to add this host"
	if !strings.Contains(out, open) || strings.Index(out, open) > strings.Index(out, "Joined as m-7") {
		t.Errorf("output %q, want the address to open before the join", out)
	}
	t.Logf("moor-runner join -portal:\n%s", out)
	if len(p.joins) != 1 || p.joins[0].ID != "m-7" || p.joins[0].Token != "tok-7" || p.joins[0].Name != "box-1" {
		t.Fatalf("joins %+v", p.joins)
	}
	key := filepath.Join(data, "moor-runner", "m-7", "runner.key")
	if len(s.svc.units) != 1 || !strings.Contains(strings.Join(s.svc.units[0].argv, " "), "-key "+key+" -prefix moor -box-image b:1") {
		t.Fatalf("units %+v, want the runner started with its key in the data folder and the portal's flags", s.svc.units)
	}
	if _, err := os.Stat("runner.key"); err == nil {
		t.Error("the join wrote runner.key in the current folder")
	}
}

func TestJoinWithOnlyThePortalCutsTheNameToSixtyCharacters(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	env := s.env()
	env.facts = fitHost
	if err := join(context.Background(), []string{"-portal", url, "-name", strings.Repeat("b", 70)}, env); err != nil {
		t.Fatal(err)
	}
	var start struct{ Name string }
	_ = json.Unmarshal([]byte(strings.TrimPrefix(p.requests[0], "/signin/device ")), &start)
	if len([]rune(start.Name)) != 60 {
		t.Errorf("the approval is named %q, %d characters", start.Name, len([]rune(start.Name)))
	}
}

func TestJoinWithOnlyThePortalRefusesAHostThatCannotRunATaskBeforeAsking(t *testing.T) {
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	env := s.env()
	env.facts = func(context.Context) hostcheck.Facts {
		return hostcheck.Facts{Docker: "not found", KVM: true, Tun: true}
	}
	err := join(context.Background(), []string{"-portal", url}, env)
	if err == nil || !strings.Contains(err.Error(), "Docker") {
		t.Fatalf("err = %v, want a refusal naming Docker", err)
	}
	if len(p.requests) != 0 {
		t.Errorf("requests %q, want none", p.requests)
	}
}

func TestJoinWithFlagsAsksForNoApproval(t *testing.T) {
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	env := s.env()
	env.facts = fitHost
	if err := join(context.Background(), joinArgs(url, filepath.Join(t.TempDir(), "runner.key")), env); err != nil {
		t.Fatal(err)
	}
	if len(p.requests) != 1 || !strings.HasPrefix(p.requests[0], "/runner/join") {
		t.Errorf("requests %q, want the join alone", p.requests)
	}
}

func TestCheckRefusesAHostWhereAnotherRunnerRuns(t *testing.T) {
	cmds := lacking("systemctl")
	cmds["systemctl"] = `case "$*" in *list-units*) echo "moor-runner-m-old.service loaded active running moor runner m-old" ;; esac`
	lines, err := checkLines(t, checkHost(t, []string{"kvm", "net/tun"}, cmds))
	if err == nil || !strings.Contains(err.Error(), "sole use of Docker") {
		t.Fatalf("err = %v, want a refusal naming sole use of Docker", err)
	}
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "no   moor-runner-m-old.service") || !strings.Contains(last, "remove that host in the portal") || !strings.Contains(last, "join again") {
		t.Errorf("line %q", last)
	}
}

func TestCheckSaysNoOtherRunnerOnAHostWithNone(t *testing.T) {
	lines, err := checkLines(t, checkHost(t, []string{"kvm", "net/tun"}, everything))
	if err != nil || !strings.HasPrefix(lines[len(lines)-1], "yes  no other moor runner") {
		t.Fatalf("err %v, lines %q", err, lines)
	}
}

func TestJoinAgainWithFlagsIsNotRefusedByItsOwnRunner(t *testing.T) {
	s := newStandIns()
	url := joinPortal(t, http.StatusOK, &s.joins)
	env := s.env()
	env.facts = func(ctx context.Context) hostcheck.Facts {
		f := fitHost(ctx)
		f.Runners = []string{"moor-runner-m-1.service"}
		return f
	}
	if err := join(context.Background(), joinArgs(url, filepath.Join(t.TempDir(), "runner.key")), env); err != nil {
		t.Fatalf("join again: %v", err)
	}
	env.facts = func(ctx context.Context) hostcheck.Facts {
		f := fitHost(ctx)
		f.Runners = []string{"moor-runner-m-old.service"}
		return f
	}
	if err := join(context.Background(), joinArgs(url, filepath.Join(t.TempDir(), "runner.key")), env); err == nil || !strings.Contains(err.Error(), "sole use of Docker") {
		t.Fatalf("err = %v, want a refusal naming sole use of Docker", err)
	}
}

func TestJoinWithOnlyThePortalSaysThePortalsSentenceWhenTheHostIsRefused(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/signin/device" {
			_, _ = w.Write([]byte(`{"device_code":"dev-1","verification_uri_complete":"https://portal.example.test/signin/device?code=BCDF-GHJK","interval":0}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"The host was refused in the browser."}`))
	}))
	t.Cleanup(srv.Close)
	s := newStandIns()
	env := s.env()
	env.facts = fitHost
	err := join(context.Background(), []string{"-portal", srv.URL}, env)
	if want := "not joined: The host was refused in the browser."; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
