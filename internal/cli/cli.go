// Package cli is the moor command line: "moor login" signs a person in through their forge's device flow on the
// portal, or with a user and password for a portal behind a sign-in proxy that takes them, and later commands act as
// that person, seeing what they see in the browser.
package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Env is what a run reads and writes: the folder the session is kept under, the input, the output and the
// environment.
type Env struct {
	ConfigDir string
	In        io.Reader
	Out, Err  io.Writer
	Getenv    func(string) string
}

const usage = `usage: moor login [-portal URL] [-user NAME, password on stdin], also sets up ssh | moor logout
       moor task ID | moor events ID | moor screen [-lines N] ID
       moor task end ID   end a task you started, so its Box is yours again
       moor task stop ID   stop a task you started, also one that still waits
       moor ssh-config [--print] sets up ssh again | moor ssh --stdio NAME, the ProxyCommand ssh-config writes
       moor skill   print the manual for an agent: every command, the ssh names and the agent tools
` + agentUsage + "\n" + hostUsage + "\n" + boxesUsage + "\n" + boxUsage

// session is how later commands reach the portal: a bearer token from the device flow, or a user and password that a
// sign-in proxy in front of the portal checks on every request.
type session struct {
	Portal   string `json:"portal"`
	Token    string `json:"token,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

var errSignedOut = errors.New("not signed in, run moor login")

// Run runs one command and gives its exit code.
func Run(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(env.Err, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "login":
		err = login(ctx, args[1:], env)
	case "logout":
		err = logout(ctx, env)
	case "compare":
		err = compare(ctx, args[1:], env)
	case "listen":
		err = listen(ctx, args[1:], env)
	case "host":
		err = host(ctx, args[1:], env)
	case "boxes":
		err = boxes(ctx, args[1:], env)
	case "box":
		err = box(ctx, args[1:], env)
	case "task", "events", "screen":
		err = onTask(ctx, args[0], args[1:], env)
	case "skill":
		err = skill(env, args[1:])
	case "ssh":
		err = sshStdio(ctx, args[1:], env)
	case "ssh-config":
		err = sshConfig(args[1:], env)
	default:
		_, _ = fmt.Fprintln(env.Err, usage)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(env.Err, "moor:", err)
		return 1
	}
	return 0
}

func (e Env) sessionFile() string { return filepath.Join(e.ConfigDir, "moor", "session.json") }

func (e Env) load() (session, error) {
	var s session
	b, err := os.ReadFile(e.sessionFile())
	if errors.Is(err, os.ErrNotExist) {
		return s, errSignedOut
	}
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return s, fmt.Errorf("read the session: %w", err)
	}
	return s, nil
}

func (e Env) save(s session) error {
	if err := os.MkdirAll(filepath.Dir(e.sessionFile()), 0o700); err != nil {
		return fmt.Errorf("keep the session: %w", err)
	}
	b, _ := json.Marshal(s)
	if err := os.WriteFile(e.sessionFile(), b, 0o600); err != nil {
		return fmt.Errorf("keep the session: %w", err)
	}
	return nil
}

// login signs in and then sets ssh up as moor ssh-config does. A failed ssh step is said, not failed on, since the
// sign-in is kept.
func login(ctx context.Context, args []string, env Env) error {
	if err := signIn(ctx, args, env); err != nil {
		return err
	}
	if err := sshSetup(env, false); err != nil {
		_, _ = fmt.Fprintf(env.Err, "ssh was not set up (%v): moor ssh-config does it later.\n", err)
	}
	return nil
}

func signIn(ctx context.Context, args []string, env Env) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	portal := fs.String("portal", env.Getenv("MOOR_PORTAL"), "the portal to sign in to (MOOR_PORTAL)")
	user := fs.String("user", "", "sign in as this user, with the password read from stdin, to a sign-in proxy that takes them")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if *portal == "" {
		return errors.New("name the portal with -portal or MOOR_PORTAL")
	}
	base := strings.TrimRight(*portal, "/")
	if *user != "" {
		return loginWithPassword(ctx, base, *user, env)
	}
	var d struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		VerifyURI  string `json:"verification_uri"`
		Complete   string `json:"verification_uri_complete"`
		Interval   int    `json:"interval"`
		ExpiresIn  int    `json:"expires_in"`
	}
	if code, err := (session{Portal: base}).call(ctx, http.MethodPost, "/signin/device", map[string]string{"name": deviceName()}, &d); err != nil || code != http.StatusOK {
		return fmt.Errorf("start the sign-in: %d %w", code, err)
	}
	if d.Complete != "" {
		_, _ = fmt.Fprintf(env.Out, "Open %s and approve\n", d.Complete)
	} else {
		_, _ = fmt.Fprintf(env.Out, "Open %s and enter %s\n", d.VerifyURI, d.UserCode)
	}
	return poll(ctx, base, d.DeviceCode, time.Duration(d.Interval)*time.Second, time.Duration(d.ExpiresIn)*time.Second, env)
}

// poll asks the portal every interval whether the person approved, until they do or the code expires.
func poll(ctx context.Context, base, device string, interval, expires time.Duration, env Env) error {
	deadline := time.Now().Add(expires)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("sign-in stopped: %w", ctx.Err())
		case <-time.After(interval):
		}
		var got struct{ Token, Login, Error string }
		code, err := (session{Portal: base}).call(ctx, http.MethodPost, "/signin/device/token", map[string]string{"device_code": device}, &got)
		switch {
		case err != nil:
			return err
		case code == http.StatusAccepted:
			continue
		case code != http.StatusOK:
			return errors.New(got.Error)
		}
		if err := env.save(session{Portal: base, Token: got.Token}); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(env.Out, "Signed in as %s\n", got.Login)
		return nil
	}
	return errors.New("the code expired before it was approved, run moor login again")
}

// loginWithPassword reads the password from the first line of stdin and keeps the pair once the portal names the
// person it lets in.
func loginWithPassword(ctx context.Context, base, user string, env Env) error {
	line, err := bufio.NewReader(env.In).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read the password: %w", err)
	}
	s := session{Portal: base, User: user, Password: strings.TrimRight(line, "\r\n")}
	if s.Password == "" {
		return errors.New("send the password on stdin")
	}
	var me struct{ Name string }
	code, err := s.call(ctx, http.MethodGet, "/api/me", nil, &me)
	if err != nil {
		return err
	}
	if code != http.StatusOK || me.Name == "" {
		return fmt.Errorf("the portal refused %s: status %d", user, code)
	}
	if err := env.save(s); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Out, "Signed in as %s\n", me.Name)
	return nil
}

func logout(ctx context.Context, env Env) error {
	s, err := env.load()
	if errors.Is(err, errSignedOut) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.Token != "" {
		if _, err := s.call(ctx, http.MethodPost, "/signout", nil, nil); err != nil {
			return err
		}
	}
	if err := os.Remove(env.sessionFile()); err != nil {
		return fmt.Errorf("forget the session: %w", err)
	}
	return nil
}

// taskVerbs are the commands that change a task, each with the portal's path for it and the line printed once it is done.
var taskVerbs = map[string]struct{ path, done string }{
	"end":  {"/end", "Ended task %s.\n"},
	"stop": {"/stop", "Stopped task %s.\n"},
}

// onTask runs a command on one task: its snapshot as JSON, its events as they come, its screen, its end or its stop.
func onTask(ctx context.Context, name string, args []string, env Env) error {
	if name == "task" && len(args) > 0 {
		if _, ok := taskVerbs[args[0]]; ok {
			return changeTask(ctx, args[0], args[1:], env)
		}
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Err)
	lines := fs.Int("lines", 0, "the screen's last lines of scrollback (screen only)")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("moor %s takes a task id", name)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	id := fs.Arg(0)
	path := "/api/tasks/" + url.PathEscape(id)
	accept := "application/json"
	switch name {
	case "events":
		path, accept = path+"/events", "text/event-stream"
	case "screen":
		path, accept = path+"/screen?"+url.Values{"lines": {strconv.Itoa(*lines)}}.Encode(), "text/plain"
	}
	resp, err := s.send(ctx, http.MethodGet, path, accept, nil, name != "events")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return readTask(ctx, name, id, resp, env.Out)
}

// changeTask ends or stops a task as the button of its page does, and prints the portal's sentence when it refuses.
func changeTask(ctx context.Context, verb string, args []string, env Env) error {
	if len(args) != 1 {
		return fmt.Errorf("moor task %s ID takes one task id", verb)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	err = s.boxCall(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(args[0])+taskVerbs[verb].path, nil, http.StatusOK, nil)
	if errors.Is(err, errNoRoute) {
		return fmt.Errorf("no task #%s", args[0])
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Out, taskVerbs[verb].done, args[0])
	return nil
}

// readTask prints the portal's answer about task id, after checking the portal found it.
func readTask(ctx context.Context, name, id string, resp *http.Response, out io.Writer) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errSignedOut
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("no task #%s", id)
	case resp.StatusCode != http.StatusOK:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("%s #%s: status %d: %s", name, id, resp.StatusCode, strings.TrimSpace(string(msg)))
	case name == "events":
		return printEvents(ctx, resp.Body, out)
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		return fmt.Errorf("read #%s: %w", id, err)
	}
	return nil
}

// printEvents prints each event's data as one line until the stream or the run ends; an interrupt is a normal end.
func printEvents(ctx context.Context, r io.Reader, out io.Writer) error {
	return eachEvent(ctx, r, func(_, data string) { _, _ = fmt.Fprintln(out, data) })
}

// eachEvent hands on the name and each data line of every event until the stream or the run ends. alive only
// tells a page the stream is open, so it is not handed on.
func eachEvent(ctx context.Context, r io.Reader, fn func(name, data string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	name := "message"
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event:"); ok {
			name = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "data:"); ok && name != "alive" {
			fn(name, strings.TrimPrefix(v, " "))
		} else if line == "" {
			name = "message"
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("read the events: %w", err)
	}
	return nil
}

// authorize sets the session's credentials on h.
func (s session) authorize(h http.Header) {
	switch {
	case s.User != "":
		h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(s.User+":"+s.Password)))
	case s.Token != "":
		h.Set("Authorization", "Bearer "+s.Token)
	}
}

// call sends body as JSON and reads a JSON answer into out.
func (s session) call(ctx context.Context, method, path string, body, out any) (int, error) {
	resp, err := s.send(ctx, method, path, "application/json", body, true)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
}

// callLimit is longer than the portal holds a call for a host that restarts.
const callLimit = 90 * time.Second

// send sends body as JSON with the session's credentials. A stream has no deadline but the run's.
func (s session) send(ctx context.Context, method, path, accept string, body any, deadline bool) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.Portal+path, r)
	if err != nil {
		return nil, fmt.Errorf("reach the portal: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept)
	s.authorize(req.Header)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if deadline {
		c.Timeout = callLimit
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach the portal: %w", err)
	}
	return resp, nil
}
