package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/cli"
)

func moor(t *testing.T, dir, url string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	env := cli.Env{ConfigDir: dir, Out: &out, Err: &out, Getenv: func(k string) string {
		if k == "MOOR_PORTAL" {
			return url
		}
		return ""
	}}
	code := cli.Run(context.Background(), args, env)
	return code, out.String()
}

func TestMoorLoginThenTasksListsOnlyThatPersonsTasks(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	srv := httptest.NewServer(r.handler)
	t.Cleanup(srv.Close)
	for _, c := range []struct {
		who  githubtest.User
		sees string
	}{
		{ana, "#21 #23"},
		{ben, "#21 #22 #23"},
	} {
		listed := loginAndList(t, r, srv.URL, c.who)
		for _, id := range []string{"#21", "#22", "#23", "#24"} {
			if strings.Contains(listed, id+" ") != strings.Contains(c.sees, id) {
				t.Errorf("%s should see only %s: %s", c.who.Login, c.sees, listed)
			}
		}
	}
}

// loginAndList runs moor login as who with a fresh config folder, checks the kept session, and gives moor tasks' list.
func loginAndList(t *testing.T, r *reachRig, url string, who githubtest.User) string {
	t.Helper()
	dir := t.TempDir()
	r.gh.SignInAs(who)
	if code, out := moor(t, dir, url, "login"); code != 0 || !strings.Contains(out, "FAKE-") || !strings.Contains(out, "Signed in as "+who.Login) {
		t.Fatalf("%s: moor login exited %d: %s", who.Login, code, out)
	}
	info, err := os.Stat(filepath.Join(dir, "moor", "session.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%s: the stored session: %v %v", who.Login, info, err)
	}
	code, out := moor(t, dir, url, "tasks")
	if code != 0 {
		t.Fatalf("%s: moor tasks exited %d: %s", who.Login, code, out)
	}
	return out
}

func TestMoorLogoutEndsTheSession(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	srv := httptest.NewServer(r.handler)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	r.gh.SignInAs(ana)
	if code, out := moor(t, dir, srv.URL, "login"); code != 0 {
		t.Fatalf("moor login exited %d: %s", code, out)
	}
	if code, out := moor(t, dir, srv.URL, "logout"); code != 0 {
		t.Fatalf("moor logout exited %d: %s", code, out)
	}
	if n := rows(t, r.app, "SELECT count(*) FROM sign_in_sessions"); n != 0 {
		t.Errorf("%d sessions outlived moor logout", n)
	}
	if code, out := moor(t, dir, srv.URL, "tasks"); code == 0 || !strings.Contains(out, "moor login") {
		t.Errorf("moor tasks after logout exited %d: %s", code, out)
	}
}
