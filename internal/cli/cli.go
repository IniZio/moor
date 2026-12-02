// Package cli is the moor command line: "moor login" signs a person in through their forge's device flow on the
// portal, or with a user and password for a portal behind a sign-in proxy that takes them, and later commands act as
// that person, seeing what they see in the browser.
package cli

import (
	"bufio"
	"bytes"
	"context"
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

const usage = `usage: moor login [-portal URL] [-user NAME, password on stdin] | moor logout
       moor tasks | moor task ID | moor events ID | moor screen [-lines N] ID | moor input ID TEXT...
` + agentUsage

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
	case "tasks":
		err = tasks(ctx, env)
	case "ask":
		err = ask(ctx, args[1:], env)
	case "try":
		err = try(ctx, args[1:], env)
	case "compare":
		err = compare(ctx, args[1:], env)
	case "listen":
		err = listen(ctx, args[1:], env)
	case "task", "events", "screen", "input":
		err = onTask(ctx, args[0], args[1:], env)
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

func login(ctx context.Context, args []string, env Env) error {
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
		Interval   int    `json:"interval"`
		ExpiresIn  int    `json:"expires_in"`
	}
	if code, err := (session{Portal: base}).call(ctx, http.MethodPost, "/signin/device", nil, &d); err != nil || code != http.StatusOK {
		return fmt.Errorf("start the sign-in: %d %w", code, err)
	}
	_, _ = fmt.Fprintf(env.Out, "Open %s and enter %s\n", d.VerifyURI, d.UserCode)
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

func tasks(ctx context.Context, env Env) error {
	s, err := env.load()
	if err != nil {
		return err
	}
	var list struct {
		Tasks []struct {
			ID, Title, State string
			Repository       struct{ Path string }
		}
	}
	code, err := s.call(ctx, http.MethodGet, "/api/tasks", nil, &list)
	switch {
	case err != nil:
		return err
	case code == http.StatusUnauthorized:
		return errSignedOut
	case code != http.StatusOK:
		return fmt.Errorf("list the tasks: status %d", code)
	}
	for _, t := range list.Tasks {
		_, _ = fmt.Fprintf(env.Out, "#%s %-10s %-30s %s\n", t.ID, t.State, t.Repository.Path, t.Title)
	}
	return nil
}

// onTask runs a command on one task: its snapshot as JSON, its events as they come, its screen, or a line typed into
// its session.
func onTask(ctx context.Context, name string, args []string, env Env) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Err)
	lines := fs.Int("lines", 0, "the screen's last lines of scrollback (screen only)")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if fs.NArg() < 1 || (name == "input") != (fs.NArg() > 1) {
		want := "a task id"
		if name == "input" {
			want = "a task id and the text to type"
		}
		return fmt.Errorf("moor %s takes %s", name, want)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	id := fs.Arg(0)
	path := "/api/tasks/" + url.PathEscape(id)
	method, want, accept := http.MethodGet, http.StatusOK, "application/json"
	var body any
	switch name {
	case "events":
		path, accept = path+"/events", "text/event-stream"
	case "screen":
		path, accept = path+"/screen?"+url.Values{"lines": {strconv.Itoa(*lines)}}.Encode(), "text/plain"
	case "input":
		path, method, want, body = path+"/input", http.MethodPost, http.StatusNoContent, map[string]string{"text": strings.Join(fs.Args()[1:], " ")}
	}
	resp, err := s.send(ctx, method, path, accept, body, name != "events")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return readTask(ctx, name, id, want, resp, env.Out)
}

// readTask prints the portal's answer about task id, after checking it is the status the command wants.
func readTask(ctx context.Context, name, id string, want int, resp *http.Response, out io.Writer) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errSignedOut
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("no task #%s", id)
	case resp.StatusCode != want:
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
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		if data, ok := strings.CutPrefix(sc.Text(), "data:"); ok {
			_, _ = fmt.Fprintln(out, strings.TrimPrefix(data, " "))
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("read the events: %w", err)
	}
	return nil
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
	switch {
	case s.User != "":
		req.SetBasicAuth(s.User, s.Password)
	case s.Token != "":
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if deadline {
		c.Timeout = 30 * time.Second
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach the portal: %w", err)
	}
	return resp, nil
}
