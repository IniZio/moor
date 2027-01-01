package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/domain"
)

// setupStart starts the repository's setup line in the work tree with bash, as the agent's own shell commands run,
// through the Box egress proxy, and returns at once. The line outlives this exec and its caller, its output going to
// a file. A marker of a run that worked, or a run still going, starts nothing: the line never runs twice at once, in
// any of the Boxes that share the work tree, as the run holds a lock in it. Nor does a line that worked in another
// Box, or the same line this Box already ran, so a line that failed is not run again by a runner that restarted.
const setupStart = `set -u
line=$1
` + boxShellEnv + `
cd "/workspace/${2:-}"
pid=/tmp/moor-setup.pid
if [ -f .git/moor-setup ]; then exit 0; fi
exec 8>>.git/moor-setup.lock
flock -n 8 || { sleep 0.5; flock -n 8; } || exit 0
if [ "$(cat .git/moor-setup-exit 2>/dev/null)" = 0 ]; then exit 0; fi
if [ -f "$pid" ] && [ -f .git/moor-setup-exit ] && [ "$(cat "$pid.line" 2>/dev/null)" = "$line" ]; then exit 0; fi
rm -f .git/moor-setup-exit
printf '%s' "$line" >"$pid.line"
nohup sh -c '"$2" -c "$1" >.git/moor-setup-out 2>&1 </dev/null 8>&-; echo $? >.git/moor-setup-exit' sh "$line" "$session" >/dev/null 2>&1 </dev/null &
echo $! >"$pid"`

// boxShellEnv is the environment of the agent's shell sessions, which the Box's entry script writes, and $session the
// shell they start, so a command runs here as root in the Box's user namespace, as it runs for the agent. No one answers
// a prompt here, so git fails rather than waits for one. A Box started from an image older than the file, whose session
// shell takes no command, gets bash as the Box user with the proxy and its own Docker alone.
const boxShellEnv = `export GIT_TERMINAL_PROMPT=0
session=bash
if [ -f "$HOME/.ssh/session-env" ]; then . "$HOME/.ssh/session-env"; session=$HOME/.ssh/ns-shell; else
export http_proxy="$HTTP_PROXY" https_proxy="$HTTPS_PROXY" no_proxy="$NO_PROXY" GIT_SSL_CAINFO="$SSL_CERT_FILE"
export DOCKER_HOST=unix:///run/user/$(id -u)/docker.sock
fi`

// setupLook says on its first line how the setup line stands: done, running, failed with its status, or lost when a
// restart of the Box left no result. The last $1 lines of the output, at most $2 bytes, follow. Done writes the marker
// from a file of this look's own, as two looks may run at once.
const setupLook = `set -u
cd "/workspace/${3:-}"
pid=/tmp/moor-setup.pid
if [ -f .git/moor-setup ]; then echo done; cat .git/moor-setup; exit 0; fi
if ! flock -n .git/moor-setup.lock true; then
	echo running
elif [ -f .git/moor-setup-exit ]; then
	code=$(cat .git/moor-setup-exit)
	part=.git/moor-setup-tail.$$
	tail -n "$1" .git/moor-setup-out | tail -c "$2" >"$part"
	if [ "$code" = 0 ]; then
		mv "$part" .git/moor-setup
		echo done; cat .git/moor-setup
	else
		echo "failed $code"; cat "$part"; rm -f "$part"
	fi
	exit 0
else
	echo lost
fi
tail -n "$1" .git/moor-setup-out 2>/dev/null | tail -c "$2"`

// OutputError is a failure that kept the tail of the output it came from. Error is the last lines on one line.
type OutputError struct{ Reason, Tail string }

func (e *OutputError) Error() string { return e.Reason }

const (
	taskKeep   = 20
	taskBytes  = 8 << 10
	buildBytes = 32 << 10
)

// setupPoll is the longest pause between two looks at a setup line, in nanoseconds; atomic, as a test that shortens it
// runs beside tests that read it.
var setupPoll = func() *atomic.Int64 { var v atomic.Int64; v.Store(int64(2 * time.Second)); return &v }()

const setupFirstPoll = 100 * time.Millisecond

// Setup runs the repository's setup line in the task's Box n, in the work tree as the Box user, once: a line that worked
// is not run again, and Setup gives the tail of its output then and every time after. A failure gives the last lines
// of its output, which say why.
func (d *Docker) Setup(ctx context.Context, t domain.TaskID, n domain.BoxName, line string) (string, error) {
	return d.SetupTail(ctx, t, n, line, nil)
}

// SetupTail is Setup that tells tail the last lines of the output while the line runs, each time they changed. A line
// still running from an earlier call is joined, so a caller that was cut off may call again and carry on.
func (d *Docker) SetupTail(ctx context.Context, t domain.TaskID, n domain.BoxName, line string, tail func(string)) (string, error) {
	return d.SetupIn(ctx, t, n, "", line, tail)
}

// SetupIn is SetupTail in the work tree at /workspace/<dir>, whose .git holds the line's markers. A Box from a warm
// state first gets the files that state's setup made, and the output, or the failure, starts with a line that names them.
func (d *Docker) SetupIn(ctx context.Context, t domain.TaskID, n domain.BoxName, dir, line string, tail func(string)) (string, error) {
	done, err := d.RunSetup(ctx, SetupRun{Task: t, Box: n, Dir: dir, Line: line}, tail)
	if err != nil || done.PutBack == "" {
		return done.Output, err
	}
	return strings.TrimRight(done.PutBack+"\n"+done.Output, "\n"), nil
}

// SetupRun is one run of the setup line. Clean refuses a work tree something changed since its checkout, before the
// line ever ran in it, so the state saved after it holds what setup left alone.
type SetupRun struct {
	Task      domain.TaskID
	Box       domain.BoxName
	Dir, Line string
	Clean     bool
}

// SetupDone is how a setup line that worked ended: the line that names the files put back before it, empty for none,
// and the tail of its output.
type SetupDone struct{ PutBack, Output string }

func (d *Docker) RunSetup(ctx context.Context, s SetupRun, tail func(string)) (SetupDone, error) {
	if err := checkTask(s.Task); err != nil {
		return SetupDone{}, err
	}
	w := workTree{d.name(s.Task, s.Box.Part()), s.Dir}
	if s.Clean {
		if err := d.untouched(ctx, w); err != nil {
			return SetupDone{}, err
		}
	}
	kept, err := d.putBack(ctx, w)
	if err != nil {
		return SetupDone{}, err
	}
	out, err := d.setupKeeping(ctx, w, s.Line, taskKeep, taskBytes, tail)
	if err != nil && kept != "" {
		err = fmt.Errorf("%s\n%w", kept, err)
	}
	return SetupDone{PutBack: kept, Output: out}, err
}

// changedScript prints what differs from the checkout, ignored files and submodules too, until the setup line ran once.
const changedScript = `set -eu
cd "/workspace/${1:-}"
[ ! -e .git/moor-setup-out ] || exit 0
[ "$(git rev-parse --short=12 HEAD)" = "$(sed 's/.* //' .git/moor-checkout)" ] || echo "another commit"
git status --porcelain --ignored
git submodule --quiet foreach --recursive 'git status --porcelain --ignored | sed "s#^\(...\)#\1$displaypath/#"'`

func (d *Docker) untouched(ctx context.Context, w workTree) error {
	changed, err := d.boxScript(ctx, w.box, changedScript, w.dir)
	if err != nil {
		return fmt.Errorf("compare the work tree with its checkout: %w", err)
	}
	if changed != "" {
		return fmt.Errorf("the state could not be saved, as the work tree was changed before setup ran:\n%s", lastLines(changed, 10))
	}
	return nil
}

// workTree is a Box container and its work tree's directory below /workspace.
type workTree struct{ box, dir string }

// setupKeeping runs the setup line in the work tree w.
func (d *Docker) setupKeeping(ctx context.Context, w workTree, line string, keep, limit int, tail func(string)) (string, error) {
	box, dir := w.box, w.dir
	if _, err := d.boxScript(ctx, box, setupStart, line, dir); err != nil {
		return "", fmt.Errorf("start the setup line: %w", err)
	}
	teller := tailTeller{tell: tail}
	longest := func() time.Duration { return time.Duration(setupPoll.Load()) }
	for pause := min(setupFirstPoll, longest()); ; pause = min(pause*2, longest()) {
		got, err := d.boxScript(ctx, box, setupLook, strconv.Itoa(keep), strconv.Itoa(limit), dir)
		if err != nil {
			return "", fmt.Errorf("look at the setup line: %w", err)
		}
		status, output, _ := strings.Cut(got, "\n")
		output = plain(output, limit)
		if out, ended, err := setupEnd(status, output); ended {
			return out, err
		}
		teller.offer(output, time.Now())
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return "", fmt.Errorf("the setup line is still running: %w", ctx.Err())
		}
	}
}

func setupEnd(status, output string) (string, bool, error) {
	word, code, _ := strings.Cut(status, " ")
	switch word {
	case "done":
		return output, true, nil
	case "failed":
		if reason := lastLines(output, 10); reason != "" {
			return "", true, &OutputError{Reason: reason, Tail: domain.OutputTail(output)}
		}
		return "", true, fmt.Errorf("the setup line exited with status %s", code)
	case "lost":
		return "", true, errors.New("the setup line ended with no result, since the Box was restarted")
	}
	return "", false, nil
}

// boxScript runs a script as the Box user in the task's Box and gives what it printed, less the last newlines.
func (d *Docker) boxScript(ctx context.Context, box, script string, args ...string) (string, error) {
	out, err := d.boxOutput(ctx, box, script, args...)
	return strings.TrimRight(out, "\n"), err
}

func (d *Docker) boxOutput(ctx context.Context, box, script string, args ...string) (string, error) {
	var out, errOut bytes.Buffer
	cmd := d.command(ctx, append([]string{"exec", "-u", d.uid(), box, "sh", "-c", script, "sh"}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := lastLines(errOut.String(), 10); msg != "" {
			return "", fmt.Errorf("docker exec: %s", msg)
		}
		return "", fmt.Errorf("docker exec: %w", err)
	}
	return out.String(), nil
}

// tailGate says when a tail is told: at once, then after gaps that double from 3s to 15s, so an hour-long line is told
// a few times a minute.
type tailGate struct {
	next time.Time
	gap  time.Duration
}

type tailTeller struct {
	tell func(string)
	gate tailGate
	told string
}

func (w *tailTeller) offer(output string, now time.Time) {
	if w.tell == nil || output == "" || output == w.told || !w.gate.due(now) {
		return
	}
	w.tell(output)
	w.told = output
}

const (
	firstTailGap = 3 * time.Second
	lastTailGap  = 15 * time.Second
)

func (g *tailGate) due(now time.Time) bool {
	if now.Before(g.next) {
		return false
	}
	g.gap = min(max(g.gap*2, firstTailGap), lastTailGap)
	g.next = now.Add(g.gap)
	return true
}

var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// plain is output as a terminal shows it: no colour codes, a redrawn line as its last drawing, no control characters.
// Output cut at limit bytes starts at a line start.
func plain(s string, limit int) string {
	if len(s) >= limit {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	lines := strings.Split(strings.ToValidUTF8(escapes.ReplaceAllString(s, ""), ""), "\n")
	for i, l := range lines {
		lines[i] = strings.Map(printable, lastDrawing(l))
	}
	return strings.Join(lines, "\n")
}

func lastDrawing(l string) string {
	l = strings.TrimRight(l, "\r")
	return l[strings.LastIndexByte(l, '\r')+1:]
}

func printable(r rune) rune {
	if r == '\t' || r >= ' ' && r != utf8.RuneError && r != 0x7f {
		return r
	}
	return -1
}
