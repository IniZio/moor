package docker

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheTailOfALongSetupLineIsToldLessAndLessOften(t *testing.T) {
	var g tailGate
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	var told []time.Duration
	for at := time.Duration(0); at <= 2*time.Minute; at += time.Second {
		if g.due(now.Add(at)) {
			told = append(told, at)
		}
	}
	want := []time.Duration{0, 3 * time.Second, 9 * time.Second, 21 * time.Second, 36 * time.Second, 51 * time.Second}
	for i, w := range want {
		if i >= len(told) || told[i] != w {
			t.Fatalf("told at %v, want it to begin %v", told, want)
		}
	}
	if len(told) != 10 || told[len(told)-1] != 111*time.Second {
		t.Errorf("told at %v, want every 15s once the gap has grown to it", told)
	}
}

func TestOutputIsShownAsATerminalShowsIt(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"colour codes are dropped":              {"\x1b[32mok\x1b[0m done", "ok done"},
		"a redrawn line is its last drawing":    {"bar 10%\rbar 55%\rbar 100%\nnext", "bar 100%\nnext"},
		"a windows line end is not a redraw":    {"one\r\ntwo", "one\ntwo"},
		"control characters are dropped":        {"a\x00b\x07c\td", "abc\td"},
		"bytes that are not text are dropped":   {"ok\xff\xfe!", "ok!"},
		"a cut line is dropped at the limit":    {"rt of a line\nwhole", "whole"},
		"output under the limit keeps its head": {"whole", "whole"},
	} {
		limit := 1 << 20
		if strings.Contains(name, "limit") && strings.Contains(name, "cut") {
			limit = len(c.in)
		}
		if got := plain(c.in, limit); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

const joinLine = "echo ran >>count.txt; for i in 1 2 3 4 5 6; do echo step$i; sleep 0.5; done; printf 'bar 10%%\\rbar 100%%\\n'"

func resetSetup(t *testing.T, box string) {
	t.Helper()
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "cd /workspace && rm -f .git/moor-setup .git/moor-setup-* /tmp/moor-setup.pid count.txt")
}

func runsOf(t *testing.T, box string) string {
	t.Helper()
	return sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "cd /workspace && wc -l < count.txt")
}

// setupJoined shows a repeated call joins a setup line still running, even after its first caller was cut off, and
// the line runs once in all.
func setupJoined(t *testing.T, d *Docker, task domain.TaskID) {
	box := d.name(task, string(Box))
	old := setupPoll.Swap(int64(200 * time.Millisecond))
	defer setupPoll.Store(old)
	resetSetup(t, box)
	joinsARunningLine(t, d, task, box)
	resetSetup(t, box)
	carriesOnAfterACut(t, d, task, box)
	resetSetup(t, box)
}

func joinsARunningLine(t *testing.T, d *Docker, task domain.TaskID, box string) {
	var mu sync.Mutex
	var tails []string
	seen := make(chan struct{})
	var once sync.Once
	type result struct {
		out string
		err error
	}
	first := make(chan result, 1)
	go func() {
		out, err := d.SetupTail(context.Background(), task, domain.MainBox, joinLine, func(s string) {
			mu.Lock()
			tails = append(tails, s)
			mu.Unlock()
			once.Do(func() { close(seen) })
		})
		first <- result{out, err}
	}()
	select {
	case <-seen:
	case <-time.After(30 * time.Second):
		t.Fatal("the running line told no output")
	}
	joined, err := d.SetupTail(context.Background(), task, domain.MainBox, joinLine, nil)
	if err != nil || !strings.Contains(joined, "step6") || !strings.HasSuffix(joined, "bar 100%") {
		t.Fatalf("the repeated call gave %q, %v, want the line's output once it ended", joined, err)
	}
	if got := <-first; got.err != nil || got.out != joined {
		t.Fatalf("the first call gave %q, %v, want %q as the joined one", got.out, got.err, joined)
	}
	if n := runsOf(t, box); n != "1" {
		t.Fatalf("the line ran %s times, want once", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(tails) == 0 || !strings.HasPrefix(tails[0], "step1") || strings.Contains(strings.Join(tails, "\n"), "\r") {
		t.Errorf("the tails were %q, want the output from its first line, with no carriage return", tails)
	}
}

func carriesOnAfterACut(t *testing.T, d *Docker, task domain.TaskID, box string) {
	cut, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	_, err := d.SetupTail(cut, task, domain.MainBox, joinLine, func(string) { once.Do(cancel) })
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a caller cut off mid-line got %v, want the line reported as still running", err)
	}
	again, err := d.SetupTail(context.Background(), task, domain.MainBox, joinLine, nil)
	if err != nil || !strings.HasSuffix(again, "bar 100%") {
		t.Fatalf("the call after the cut gave %q, %v, want the line's output", again, err)
	}
	if n := runsOf(t, box); n != "1" {
		t.Fatalf("the line ran %s times across the cut, want once", n)
	}
}
