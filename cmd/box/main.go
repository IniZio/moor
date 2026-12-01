// Command box is the desk's box tool. "box start" starts the task's Box on its first shell command, so a task that
// only reads never starts one. The named verbs start, run in, address and stop the task's other Boxes. "box local"
// tells the bash wrapper which command lines run on the desk instead.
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
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const usage = "usage: box start [NAME [--fresh]] | box exec NAME -- command... | box port NAME PORT | box stop NAME | box list | box local <command line> | box read <command line>"

// Exit codes of box start, as timeout(1) and env(1) use them: 124 the wait ran out, 125 the start failed.
const (
	exitStillStarting = 124
	exitFailed        = 125
)

// timing is how box start waits: a progress line every tick, at most wait in all, and a growing pause between tries
// while the portal cannot be reached.
type timing struct{ tick, wait, backoff, maxBackoff time.Duration }

var live = timing{tick: 15 * time.Second, wait: 9 * time.Minute, backoff: time.Second, maxBackoff: 30 * time.Second}

// sshTool runs a command on the address the portal gave for a Box. Nothing here derives that address from a name.
var sshTool = "/usr/local/bin/box-ssh"

func main() { os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, live)) }

func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

// request is one parsed command line. bare is the bare "box start", which means the main Box and stays silent, since
// the bash wrapper runs it ahead of the agent's own command.
type request struct {
	verb   string
	name   domain.BoxName
	bare   bool
	fresh  bool
	port   int
	argv   []string
	reason string
}

var errUsage = errors.New(usage)

// parse reads a command line. The name of a verb that takes one is checked here, so a bad one sends nothing.
func parse(args []string) (request, error) {
	if len(args) == 0 {
		return request{}, errUsage
	}
	r, rest := request{verb: args[0], reason: reasonFor([]string{strings.Join(append([]string{"box"}, args...), " ")})}, args[1:]
	switch r.verb {
	case "start":
		return parseStart(r, rest)
	case "stop":
		if len(rest) != 1 {
			return r, errUsage
		}
		return named(r, rest[0])
	case "list":
		if len(rest) != 0 {
			return r, errUsage
		}
		return r, nil
	case "exec":
		if len(rest) < 3 || rest[1] != "--" {
			return r, errUsage
		}
		r.argv = rest[2:]
		return named(r, rest[0])
	case "port":
		return parsePort(r, rest)
	}
	return r, errUsage
}

func named(r request, s string) (request, error) {
	var err error
	r.name, err = domain.ParseBoxName(s)
	return r, err //nolint:wrapcheck // the name's own message says what is wrong
}

func parseStart(r request, args []string) (request, error) {
	var names []string
	if len(args) == 2 && args[0] == "--for" {
		r.bare, r.name, r.reason = true, domain.MainBox, reasonFor(args[1:])
		return r, nil
	}
	for _, a := range args {
		switch {
		case a == "--fresh":
			r.fresh = true
		case strings.HasPrefix(a, "-"):
			return r, errUsage
		default:
			names = append(names, a)
		}
	}
	switch {
	case len(names) == 0 && !r.fresh:
		r.bare, r.name, r.reason = true, domain.MainBox, ""
		return r, nil
	case len(names) != 1:
		return r, errUsage
	}
	return named(r, names[0])
}

func parsePort(r request, args []string) (request, error) {
	if len(args) != 2 {
		return r, errUsage
	}
	p, err := strconv.Atoi(args[1])
	if err != nil || p < 1 || p > 65535 {
		return r, fmt.Errorf("%q is not a port", args[1])
	}
	r.port = p
	return named(r, args[0])
}

func run(args []string, getenv func(string) string, out, errw io.Writer, tm timing) int {
	if code, ok := deskVerb(args, getenv, out, errw); ok {
		return code
	}
	r, err := parse(args)
	if err != nil {
		say(errw, "box: %v\n", err)
		return 2
	}
	if r.verb == "port" {
		// The name is the Box's address on the task's network, which Docker's DNS answers for every Box.
		say(out, "http://%s:%d\n", r.name, r.port)
		say(errw, "reachable from every Box of this task. A person cannot open it: take a screenshot in a Box and publish it.\n")
		return 0
	}
	portal, task, token := getenv("MOOR_PORTAL"), getenv("MOOR_TASK"), getenv("MOOR_TASK_TOKEN")
	for name, v := range map[string]string{"MOOR_PORTAL": portal, "MOOR_TASK": task, "MOOR_TASK_TOKEN": token} {
		if v == "" {
			say(errw, "box: %s is not set: this command runs on a task's desk\n", name)
			return 2
		}
	}
	base := strings.TrimRight(portal, "/") + "/internal/tasks/" + url.PathEscape(task)
	one := base + "/boxes/" + url.PathEscape(string(r.name))
	switch {
	case r.bare:
		_, code := ask(http.MethodPost, base+"/box", token, r.reason, errw, tm)
		return code
	case r.verb == "start":
		return startNamed(one, r, token, out, errw, tm)
	case r.verb == "exec":
		return execIn(one, r, token, out, errw, tm)
	case r.verb == "stop":
		return stop(one, r.name, token, out, errw, tm)
	}
	return list(base+"/boxes", token, out, errw, tm)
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

// ask makes the call that brings a Box up and reports how it went, waiting as long as the start takes. The code is 0
// when the Box runs, with its answer.
func ask(method, endpoint, token, reason string, errw io.Writer, tm timing) (wire.BoxAnswer, int) {
	ctx, cancel := context.WithTimeout(context.Background(), tm.wait)
	defer cancel()
	tick := time.NewTicker(tm.tick)
	defer tick.Stop()
	for pause := tm.backoff; ; pause = min(2*pause, tm.maxBackoff) {
		got, err := waiting(ctx, tick.C, errw, func() (wire.BoxAnswer, error) { return once(ctx, method, endpoint, token, reason) })
		var u unreachable
		switch {
		case ctx.Err() != nil:
			return got, stillStarting(errw)
		case errors.As(err, &u):
			say(errw, "moor: %v, trying again\n", u.err)
			if !sleep(ctx, pause) {
				return got, stillStarting(errw)
			}
			continue
		case err != nil:
			say(errw, "moor: the Box did not start: %v\n", err)
			return got, exitFailed
		case got.Box == wire.BoxFailed:
			say(errw, "moor: the Box did not start: %s\n", got.Reason)
			return got, exitFailed
		case got.SetupFailed != "":
			say(errw, "moor: the Box started but its setup failed, its last lines:\n%s\n", strings.TrimRight(got.SetupFailed, "\n"))
			return got, exitFailed
		case got.Restarted:
			say(errw, "Box restarted, earlier processes are gone\n")
		}
		return got, 0
	}
}

// workspace is where a Box's work tree is unless the portal says otherwise.
const workspace = "/workspace"

func startNamed(endpoint string, r request, token string, out, errw io.Writer, tm timing) int {
	if r.fresh {
		endpoint += "?fresh=1"
	}
	began := time.Now()
	got, code := ask(http.MethodPost, endpoint, token, r.reason, errw, tm)
	if code != 0 {
		return code
	}
	tree := orDefault(got.Tree, workspace)
	if got.Box == wire.BoxRunning {
		say(out, "%s already running, %s\n", r.name, tree)
	} else {
		say(out, "%s ready in %.1fs, %s\n", r.name, time.Since(began).Seconds(), tree)
	}
	return 0
}

// execIn asks the portal for the Box, which starts it when stopped and refuses a name it does not know, then runs the
// command on the address the portal gave. The command's own exit code is the tool's.
func execIn(endpoint string, r request, token string, out, errw io.Writer, tm timing) int {
	got, code := ask(http.MethodGet, endpoint, token, r.reason, errw, tm)
	if code != 0 {
		return code
	}
	if got.Reach == "" {
		say(errw, "moor: the portal gave no way into Box %s\n", r.name)
		return exitFailed
	}
	tree := orDefault(got.Tree, workspace)
	remote := "cd " + quote(tree) + " 2>/dev/null || cd " + workspace + " 2>/dev/null; exec"
	for _, a := range r.argv {
		remote += " " + quote(a)
	}
	c := exec.Command(sshTool, got.Reach, remote)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, out, errw
	err := c.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.ExitCode()
	}
	say(errw, "moor: could not run the command in Box %s: %v\n", r.name, err)
	return exitFailed
}

// quote is s as one word for a POSIX shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func stop(endpoint string, name domain.BoxName, token string, out, errw io.Writer, tm timing) int {
	if _, ok := plainCall(http.MethodDelete, endpoint, token, errw, tm); !ok {
		return exitFailed
	}
	say(out, "%s stopped\n", name)
	return 0
}

func list(endpoint, token string, out, errw io.Writer, tm timing) int {
	text, ok := plainCall(http.MethodGet, endpoint, token, errw, tm)
	if !ok {
		return exitFailed
	}
	var boxes []struct{ Name, State string }
	var wrapped struct {
		Boxes []struct{ Name, State string }
	}
	switch err := json.Unmarshal(text, &boxes); {
	case err == nil:
	case json.Unmarshal(text, &wrapped) == nil:
		boxes = wrapped.Boxes
	default:
		say(errw, "moor: the portal's answer is not a Box list: %q\n", reasonOf(text))
		return exitFailed
	}
	for _, b := range boxes {
		say(out, "%s %s\n", orDefault(b.Name, string(domain.MainBox)), b.State)
	}
	return 0
}

// plainCall makes a call that answers at once, and gives the body of a 2xx answer. It says why when there is none.
func plainCall(method, endpoint, token string, errw io.Writer, tm timing) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), tm.wait)
	defer cancel()
	status, text, err := call(ctx, method, endpoint, token, "")
	switch {
	case err != nil:
		say(errw, "moor: %v\n", err)
	case status < 200 || status > 299:
		say(errw, "moor: the portal answered %d: %s\n", status, reasonOf(text))
	default:
		return text, true
	}
	return nil, false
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

func once(ctx context.Context, method, endpoint, token, why string) (wire.BoxAnswer, error) {
	var got wire.BoxAnswer
	status, text, err := call(ctx, method, endpoint, token, why)
	if err != nil {
		return got, err
	}
	reason := reasonOf(text)
	switch {
	case status == http.StatusBadGateway && strings.HasPrefix(reason, proxyUnreachable):
		return got, unreachable{fmt.Errorf("could not reach the portal (%s)", reason)}
	case status == http.StatusServiceUnavailable:
		return got, unreachable{errors.New(strings.TrimSuffix(reason, " Run the command again."))}
	case status == http.StatusNotFound && method == http.MethodGet:
		return got, fmt.Errorf("the portal answered %d: %s. Start it with box start %s", status, reason, path.Base(endpoint))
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
