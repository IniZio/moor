package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/hostcheck"
	"github.com/IniZio/moor/internal/runner"
)

// hostWithUnit is a host whose user systemd runs the moor runner m-old of the portal at linkAt, with a key file.
func hostWithUnit(t *testing.T, s *standIns, linkAt string) (keyFile string) {
	t.Helper()
	dir := t.TempDir()
	keyFile = filepath.Join(dir, "runner.key")
	if _, err := keyFor(keyFile); err != nil {
		t.Fatal(err)
	}
	u, err := unitFor("/old/runner", options{id: "m-old", portal: linkAt, keyFile: keyFile, prefix: "px", slots: 3, cloneURL: runner.DefaultCloneURL, keepImages: true, images: docker.Images{Box: "old:1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, u.name), []byte(u.text()), 0o600); err != nil {
		t.Fatal(err)
	}
	return keyFile
}

func updateEnv(s *standIns, dir string, runners []string) joinEnv {
	env := s.env()
	env.facts = func(ctx context.Context) hostcheck.Facts {
		f := fitHost(ctx)
		f.Runners = append([]string(nil), runners...)
		return f
	}
	env.same = func(_ context.Context, linkAt string) (options, bool) {
		return userService{dir: dir}.sameRunner(runners, linkAt)
	}
	return env
}

func TestPastingTheLineAgainUpdatesTheRunnerOfTheSamePortalInPlace(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	linkAt, _ := linkURL(url)
	keyFile := hostWithUnit(t, s, linkAt)
	env := updateEnv(s, filepath.Dir(keyFile), []string{"moor-runner-m-old.service"})
	if err := join(context.Background(), []string{"-portal", url, "-name", "box-1"}, env); err != nil {
		t.Fatalf("join: %v\n%s", err, s.out.String())
	}
	if len(p.requests) != 0 {
		t.Fatalf("requests %q, want no approval and no enrolment", p.requests)
	}
	if len(s.svc.units) != 1 {
		t.Fatalf("units %+v, want one rewrite", s.svc.units)
	}
	u := s.svc.units[0]
	want := []string{"/opt/moor/runner", "-portal", linkAt, "-id", "m-old", "-key", keyFile, "-prefix", "px", "-keep-old-images", "-slots", "3"}
	if u.name != "moor-runner-m-old.service" || strings.Join(u.argv, "\n") != strings.Join(want, "\n") {
		t.Fatalf("unit %s runs %q, want %q", u.name, u.argv, want)
	}
	out := s.out.String()
	for _, say := range []string{"Updated moor-runner-m-old.service to build " + version + ".", "Logs: journalctl --user -u moor-runner-m-old.service"} {
		if !strings.Contains(out, say) {
			t.Errorf("the output lacks %q:\n%s", say, out)
		}
	}
	if strings.Contains(out, "Started") || strings.Contains(out, "Joined") {
		t.Errorf("output says a first join:\n%s", out)
	}
}

func TestPastingTheLineOnAHostWithARunnerOfAnotherPortalIsRefusedAsBefore(t *testing.T) {
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	keyFile := hostWithUnit(t, s, "wss://other.example.test/runner/link")
	env := updateEnv(s, filepath.Dir(keyFile), []string{"moor-runner-m-old.service"})
	err := join(context.Background(), []string{"-portal", url}, env)
	if err == nil || !strings.Contains(err.Error(), "sole use of Docker") || len(p.requests) != 0 || len(s.svc.units) != 0 {
		t.Fatalf("err = %v, %d requests, %d units, want the refusal", err, len(p.requests), len(s.svc.units))
	}
}

func TestPastingTheLineOnAHostWithNoRunnerAsksForApprovalAsBefore(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	env := updateEnv(s, t.TempDir(), nil)
	if err := join(context.Background(), []string{"-portal", url, "-name", "box-1"}, env); err != nil {
		t.Fatal(err)
	}
	if len(p.joins) != 1 || len(s.svc.units) != 1 || s.svc.units[0].name != "moor-runner-m-7.service" || !strings.Contains(s.out.String(), "Started") {
		t.Fatalf("joins %+v, units %+v, out %s", p.joins, s.svc.units, s.out.String())
	}
}
