// Command box is the desk's box tool. "box start --for" starts the task's main Box on its first shell command, so a
// task that only reads never starts one. "box local" tells the bash wrapper which command lines run on the desk
// instead. The desk's MCP tools start, run in, address and stop the task's Boxes.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

const usage = "usage: box start --for <command line> | box local <command line> | box read <command line>"

// moved are the verbs the desk's MCP tools took over, each with its tool.
var moved = map[string]string{"start": "box_start", "exec": "box_exec", "port": "box_port", "stop": "box_stop", "list": "box_list"}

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
	if code, ok := deskVerb(args, getenv, out, errw); ok {
		return code
	}
	if len(args) != 3 || args[0] != "start" || args[1] != "--for" {
		if tool, ok := moved[first(args)]; ok {
			say(errw, "box: box %s moved: use the %s tool\n", args[0], tool)
		} else {
			say(errw, "box: %s\n", usage)
		}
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
	return ask(endpoint, token, reasonFor(args[2:]), errw, tm)
}

func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// reasonFor is the command that made the Box start, as the run page shows it: one line of at most 120 characters.
func reasonFor(line []string) string {
	if len(line) == 0 {
		return ""
	}
	cmd, _ := innerCommand(line[0])
	if cmd == "" {
		cmd = line[0]
	}
	r := []rune(strings.Join(strings.Fields(cmd), " "))
	return string(r[:min(len(r), 120)])
}

// deskRead runs line on the desk when it only reads, exiting toBox when it goes to the Box instead.
func deskRead(line string, getenv func(string) string, out, errw io.Writer) int {
	dir, err := os.Getwd()
	self, serr := os.Executable()
	if err != nil || serr != nil {
		return toBox
	}
	rd := reading{
		roots: deskRoots, env: readerEnv(getenv("HOME")), limit: time.Minute, maxOut: 4 << 20, confine: true, self: self,
		lookup: lookupIn("/usr/local/bin", "/usr/bin", "/bin"),
	}
	return rd.read(line, dir, out, errw)
}

// deskVerb runs the verbs the bash wrapper gives the desk itself. It is false for a verb that is not one of them.
func deskVerb(args []string, getenv func(string) string, out, errw io.Writer) (int, bool) {
	switch {
	case len(args) == 2 && args[0] == "local":
		return local(args[1], out, errw), true
	case len(args) == 2 && args[0] == "read":
		return deskRead(args[1], getenv, out, errw), true
	case len(args) == 2 && args[0] == "deny":
		say(errw, "%s\n", args[1])
		return 2, true
	case len(args) == 3 && args[0] == "exit-echo":
		return exitEchoOf(args[1], args[2], out, errw), true
	case len(args) >= 3 && args[0] == "confine":
		say(errw, "box: %v\n", confine(args[1], args[2:], os.Environ()))
		return 126, true
	}
	return 0, false
}

// local prints the route of line for the bash wrapper: exit 0 with the folder file, "echo" when the line ends in an
// exit echo, and the argv, each ended by a NUL, to run on the desk; 3 to run nowhere; 1 to send to the Box.
func local(line string, out, errw io.Writer) int {
	r := routeOf(line)
	switch {
	case r.skip:
		say(errw, "moor: Claude Code's shell snapshot is not taken on the desk\n")
		return 3
	case r.run == nil:
		return 1
	}
	echo := ""
	if r.echo != "" {
		echo = "echo"
	}
	for _, s := range append([]string{r.cwdFile, echo}, r.run...) {
		say(out, "%s\x00", s)
	}
	return 0
}

// exitEchoOf prints the exit echo that ends line, once the command before it exited with code.
func exitEchoOf(code, line string, out, errw io.Writer) int {
	n, err := strconv.Atoi(code)
	r := routeOf(line)
	if err != nil || r.echo == "" {
		say(errw, "box: %q ends in no exit echo\n", line)
		return 2
	}
	say(out, "%s", echoed(r.echo, n))
	return 0
}

// unreachable is a call that got no answer from the portal, which box start tries again: the portal, the runner or
// the desk proxy is restarting, and the start the portal resumes is the one already under way.
type unreachable struct{ err error }

func (u unreachable) Error() string { return u.err.Error() }

// ask makes the call that brings the main Box up and reports how it went, waiting as long as the start takes. The
// code is 0 when the Box runs.
func ask(endpoint, token, reason string, errw io.Writer, tm timing) int {
	ctx, cancel := context.WithTimeout(context.Background(), tm.wait)
	defer cancel()
	tick := time.NewTicker(tm.tick)
	defer tick.Stop()
	for pause := tm.backoff; ; pause = min(2*pause, tm.maxBackoff) {
		got, err := waiting(ctx, tick.C, errw, func() (wire.BoxAnswer, error) { return once(ctx, endpoint, token, reason) })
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
		case got.PutBack != "":
			say(errw, "%s\n", got.PutBack)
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

// call sends one request with the task's token, and the reason as its body when there is one. A call that got no
// answer is an unreachable error.
func call(ctx context.Context, method, endpoint, token, reason string) (int, []byte, error) {
	var body io.Reader
	if reason != "" {
		b, _ := json.Marshal(struct {
			Reason string `json:"reason"`
		}{reason})
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, fmt.Errorf("the call: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, unreachable{fmt.Errorf("could not reach the portal (%w)", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil, unreachable{fmt.Errorf("could not reach the portal (%w)", err)}
	}
	return resp.StatusCode, text, nil
}

func once(ctx context.Context, endpoint, token, why string) (wire.BoxAnswer, error) {
	var got wire.BoxAnswer
	status, text, err := call(ctx, http.MethodPost, endpoint, token, why)
	if err != nil {
		return got, err
	}
	reason := reasonOf(text)
	switch {
	case status == http.StatusBadGateway && strings.HasPrefix(reason, proxyUnreachable):
		return got, unreachable{fmt.Errorf("could not reach the portal (%s)", reason)}
	case status == http.StatusServiceUnavailable:
		return got, unreachable{errors.New(strings.TrimSuffix(reason, " Run the command again."))}
	case status != http.StatusOK:
		return got, fmt.Errorf("the portal answered %d: %s", status, reason)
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
