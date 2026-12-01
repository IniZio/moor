// Package cli is the moor command line: "moor login" signs a person in through their forge's device flow on the
// portal, and later commands act as that person, seeing what they see in the browser.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Env is what a run reads and writes: the folder the session is kept under, the output and the environment.
type Env struct {
	ConfigDir string
	Out, Err  io.Writer
	Getenv    func(string) string
}

const usage = "usage: moor login [-portal URL] | moor logout | moor tasks"

type session struct {
	Portal string `json:"portal"`
	Token  string `json:"token"`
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
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if *portal == "" {
		return errors.New("name the portal with -portal or MOOR_PORTAL")
	}
	base := strings.TrimRight(*portal, "/")
	var d struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		VerifyURI  string `json:"verification_uri"`
		Interval   int    `json:"interval"`
		ExpiresIn  int    `json:"expires_in"`
	}
	if code, err := call(ctx, http.MethodPost, base+"/signin/device", "", nil, &d); err != nil || code != http.StatusOK {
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
		code, err := call(ctx, http.MethodPost, base+"/signin/device/token", "", map[string]string{"device_code": device}, &got)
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

func logout(ctx context.Context, env Env) error {
	s, err := env.load()
	if errors.Is(err, errSignedOut) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := call(ctx, http.MethodPost, s.Portal+"/signout", s.Token, nil, nil); err != nil {
		return err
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
	code, err := call(ctx, http.MethodGet, s.Portal+"/api/tasks", s.Token, nil, &list)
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

// call sends body as JSON with the bearer token, when there is one, and reads a JSON answer into out.
func call(ctx context.Context, method, url, token string, body, out any) (int, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return 0, fmt.Errorf("reach the portal: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	c := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		return 0, fmt.Errorf("reach the portal: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
}
