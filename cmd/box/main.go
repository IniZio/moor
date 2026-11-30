// Command box is the desk's box tool. "box start" starts the task's Box on its first shell command, so a task that
// only reads never starts one. "box local" tells the bash wrapper which command lines run on the desk instead.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

const usage = "usage: box start | box local <command line>"

// Exit codes of box start, as timeout(1) and env(1) use them: 124 the wait ran out, 125 the start failed.
const (
	exitStillStarting = 124
	exitFailed        = 125
)

// timing is how box start waits: a progress line every tick, at most wait in all, and a growing pause between tries
// while the portal cannot be reached.
type timing struct{ tick, wait, backoff, maxBackoff time.Duration }

var live = timing{tick: 15 * time.Second, wait: 9 * time.Minute, backoff: time.Second, maxBackoff: 30 * time.Second}

func main() { os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, live)) }

func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

func run(args []string, getenv func(string) string, out, errw io.Writer, tm timing) int {
	switch {
	case len(args) == 2 && args[0] == "local":
		return local(args[1], out, errw)
	case len(args) != 1 || args[0] != "start":
		say(errw, "box: %s\n", usage)
		return 2
	}
	portal, task, token := getenv("MOOR_PORTAL"), getenv("MOOR_TASK"), getenv("MOOR_TASK_TOKEN")
	for name, v := range map[string]string{"MOOR_PORTAL": portal, "MOOR_TASK": task, "MOOR_TASK_TOKEN": token} {
		if v == "" {
			say(errw, "box: %s is not set: this command runs on a task's desk\n", name)
			return 2
		}
	}
	endpoint := strings.TrimRight(portal, "/") + "/internal/tasks/" + url.PathEscape(task) + "/box"
	return start(endpoint, token, errw, tm)
}

// local prints the route of line for the bash wrapper: exit 0 with the folder file and the argv, each ended by a NUL,
// to run on the desk; 3 to run nowhere; 1 to send to the Box.
func local(line string, out, errw io.Writer) int {
	r := routeOf(line)
	switch {
	case r.skip:
		say(errw, "moor: Claude Code's shell snapshot is not taken on the desk\n")
		return 3
	case r.run == nil:
		return 1
	}
	for _, s := range append([]string{r.cwdFile}, r.run...) {
		say(out, "%s\x00", s)
	}
	return 0
}

// unreachable is a call that got no answer from the portal, which box start tries again: the portal, the runner or
// the desk proxy is restarting, and the start the portal resumes is the one already under way.
type unreachable struct{ err error }

func (u unreachable) Error() string { return u.err.Error() }

func start(endpoint, token string, errw io.Writer, tm timing) int {
	ctx, cancel := context.WithTimeout(context.Background(), tm.wait)
	defer cancel()
	tick := time.NewTicker(tm.tick)
	defer tick.Stop()
	for pause := tm.backoff; ; pause = min(2*pause, tm.maxBackoff) {
		got, err := waiting(ctx, tick.C, errw, func() (wire.BoxAnswer, error) { return once(ctx, endpoint, token) })
		var u unreachable
		switch {
		case ctx.Err() != nil:
			return stillStarting(errw)
		case errors.As(err, &u):
			say(errw, "moor: %v, trying again\n", u.err)
			if !sleep(ctx, pause) {
				return stillStarting(errw)
			}
			continue
		case err != nil:
			say(errw, "moor: the Box did not start: %v\n", err)
			return exitFailed
		case got.Box == wire.BoxFailed:
			say(errw, "moor: the Box did not start: %s\n", got.Reason)
			return exitFailed
		case got.SetupFailed != "":
			say(errw, "moor: the Box started but its setup failed, its last lines:\n%s\n", strings.TrimRight(got.SetupFailed, "\n"))
			return exitFailed
		case got.Restarted:
			say(errw, "Box restarted, earlier processes are gone\n")
		}
		return 0
	}
}

func waiting(ctx context.Context, tick <-chan time.Time, errw io.Writer, call func() (wire.BoxAnswer, error)) (wire.BoxAnswer, error) {
	type result struct {
		got wire.BoxAnswer
		err error
	}
	done := make(chan result, 1)
	go func() { got, err := call(); done <- result{got, err} }()
	for {
		select {
		case <-tick:
			say(errw, "moor: starting the Box…\n")
		case r := <-done:
			return r.got, r.err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func stillStarting(errw io.Writer) int {
	say(errw, "moor: the Box is still starting, run the command again\n")
	return exitStillStarting
}

const proxyUnreachable = "the proxy could not reach the upstream"

func once(ctx context.Context, endpoint, token string) (wire.BoxAnswer, error) {
	var got wire.BoxAnswer
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return got, fmt.Errorf("the call: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return got, unreachable{fmt.Errorf("could not reach the portal (%w)", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return got, unreachable{fmt.Errorf("could not reach the portal (%w)", err)}
	}
	reason := reasonOf(text)
	switch {
	case resp.StatusCode == http.StatusBadGateway && strings.HasPrefix(reason, proxyUnreachable):
		return got, unreachable{fmt.Errorf("could not reach the portal (%s)", reason)}
	case resp.StatusCode == http.StatusServiceUnavailable:
		return got, unreachable{errors.New(strings.TrimSuffix(reason, " Run the command again."))}
	case resp.StatusCode != http.StatusOK:
		return got, fmt.Errorf("the portal answered %d: %s", resp.StatusCode, reason)
	}
	if err := json.Unmarshal(text, &got); err != nil || got.Box == "" {
		return got, fmt.Errorf("the portal's answer is not a Box start: %q", reason)
	}
	return got, nil
}

// reasonOf is the error a JSON answer names, or the answer's text, cut to 4 KiB.
func reasonOf(text []byte) string {
	var e struct{ Error string }
	if json.Unmarshal(text, &e) == nil && e.Error != "" {
		text = []byte(e.Error)
	}
	return strings.TrimSpace(string(text[:min(len(text), 4096)]))
}
