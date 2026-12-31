package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loginIn(t *testing.T, home, portal string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	env := Env{ConfigDir: filepath.Join(home, ".config"), In: strings.NewReader(""), Out: &out, Err: &errb, Getenv: func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}}
	code := Run(context.Background(), []string{"login", "-portal", portal}, env)
	return out.String(), errb.String(), code
}

func approvingPortal(t *testing.T) string {
	t.Helper()
	srv, _ := devicePortal(t, func(base string) map[string]any {
		return map[string]any{"device_code": "d", "user_code": "BCDF-GHJK", "verification_uri": base + "/signin/device", "interval": 0, "expires_in": 5}
	})
	return srv.URL
}

// One login leaves the person able to ssh in: the block for *.moor and the key it names.
func TestLoginSetsUpSSHLikeSSHConfig(t *testing.T) {
	home := t.TempDir()
	out, errText, code := loginIn(t, home, approvingPortal(t))
	if code != 0 {
		t.Fatalf("login exited %d: %s", code, errText)
	}
	conf, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		t.Fatalf("login wrote no ssh config: %v", err)
	}
	key := filepath.Join(home, ".config", "moor", "ssh", "id_ed25519")
	wantBlock(t, string(conf), key)
	wantKeyPair(t, key)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); !strings.HasPrefix(lines[len(lines)-1], "Now type ssh t") {
		t.Errorf("login ended with %q, want what ssh-config prints", out)
	}
}

func TestLoginTwiceLeavesOneBlockAndTheSameKey(t *testing.T) {
	home, portal := t.TempDir(), approvingPortal(t)
	if _, errText, code := loginIn(t, home, portal); code != 0 {
		t.Fatalf("login exited %d: %s", code, errText)
	}
	conf := filepath.Join(home, ".ssh", "config")
	first, err := os.ReadFile(conf)
	if err != nil {
		t.Fatalf("login wrote no ssh config: %v", err)
	}
	key := filepath.Join(home, ".config", "moor", "ssh", "id_ed25519")
	pub := wantKeyPair(t, key)
	if _, errText, code := loginIn(t, home, portal); code != 0 {
		t.Fatalf("a second login exited %d: %s", code, errText)
	}
	second, _ := os.ReadFile(conf)
	if string(second) != string(first) || strings.Count(string(second), sshBegin) != 1 {
		t.Errorf("a second login changed the file:\n%s\nwant\n%s", second, first)
	}
	again, _ := os.ReadFile(key + ".pub")
	if !bytes.Equal(again, pub) {
		t.Error("a second login made a new key")
	}
}

// A read-only or missing ssh place does not undo the sign-in: login exits 0 and says what was not done.
func TestLoginStillSucceedsWhenSSHCannotBeSetUp(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".ssh"), []byte("a file where the folder should be"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errText, code := loginIn(t, home, approvingPortal(t))
	if code != 0 || !strings.Contains(out, "Signed in as ana@example.com") {
		t.Fatalf("login: %d %q %q", code, out, errText)
	}
	if !strings.Contains(errText, "ssh was not set up") || !strings.Contains(errText, "moor ssh-config") || strings.Count(errText, "\n") != 1 {
		t.Errorf("login said %q, want one sentence that ssh was not set up and moor ssh-config does it later", errText)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "moor", "session.json")); err != nil {
		t.Errorf("the sign-in was not kept: %v", err)
	}
}

func TestFailedLoginWritesNoSSHSetup(t *testing.T) {
	home := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusInternalServerError) }))
	t.Cleanup(srv.Close)
	if _, _, code := loginIn(t, home, srv.URL); code != 1 {
		t.Fatalf("a failed login exited %d, want 1", code)
	}
	var made []string
	entries, _ := filepath.Glob(filepath.Join(home, ".*"))
	made = append(made, entries...)
	if len(made) > 0 {
		t.Errorf("a failed login wrote %v", made)
	}
}
