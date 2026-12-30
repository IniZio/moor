package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/hostcheck"
)

func TestAJoinRefusedForAnotherRunnerEndsWithOnePlainSentenceOnStderr(t *testing.T) {
	s := newStandIns()
	url := joinPortal(t, 200, &s.joins)
	env := s.env()
	env.facts = func(ctx context.Context) hostcheck.Facts {
		f := fitHost(ctx)
		f.Runners = []string{"moor-runner-m-old.service"}
		return f
	}
	args := append([]string{"join"}, joinArgs(url, filepath.Join(t.TempDir(), "runner.key"))...)
	err := join(context.Background(), args[1:], env)
	var stderr bytes.Buffer
	report(&stderr, args, err)
	if want := "moor-runner: not joined: this host cannot run a task without sole use of Docker\n"; stderr.String() != want {
		t.Errorf("stderr %q, want %q", stderr.String(), want)
	}
	if out := s.out.String(); !strings.Contains(out, "moor-runner-m-old.service already runs a moor runner here and drives the same Docker: remove that host in the portal") {
		t.Errorf("the check's line does not say why another runner matters:\n%s", out)
	}
}

func TestTheLongRunningRunnerStillReportsItsErrorAsALogRecord(t *testing.T) {
	var buf bytes.Buffer
	was := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(was) })
	var stderr bytes.Buffer
	report(&stderr, []string{"-portal", "wss://portal.example/runner/link"}, errors.New("run: link closed"))
	if stderr.Len() != 0 || !strings.Contains(buf.String(), "ERROR runner err=") {
		t.Errorf("stderr %q, log %q, want the error as a log record", stderr.String(), buf.String())
	}
}
