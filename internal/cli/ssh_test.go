package cli

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runIn(t *testing.T, home string, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	env := Env{ConfigDir: filepath.Join(home, ".config"), In: strings.NewReader(""), Out: &out, Err: &errb, Getenv: func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}}
	code := Run(context.Background(), args, env)
	return out.String(), errb.String(), code
}

// The block goes between its two marker lines and a second run replaces only it: the other hosts, the comments and the
// last line with no newline keep every byte.
func TestSSHConfigWritesOneBlockAndASecondRunReplacesOnlyIt(t *testing.T) {
	home := t.TempDir()
	conf := filepath.Join(home, ".ssh", "config")
	if err := os.MkdirAll(filepath.Dir(conf), 0o700); err != nil {
		t.Fatal(err)
	}
	theirs := "# my hosts\nHost work\n  HostName 10.0.0.2\n  User me\n\nHost *\n  ServerAliveInterval 30"
	if err := os.WriteFile(conf, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errText, code := runIn(t, home, "ssh-config")
	if code != 0 {
		t.Fatalf("ssh-config exited %d: %s", code, errText)
	}
	first, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	got := string(first)
	if !strings.HasPrefix(got, theirs+"\n") {
		t.Fatalf("the file no longer starts with what was there:\n%s", got)
	}
	block := strings.TrimPrefix(got, theirs+"\n")
	key := filepath.Join(home, ".config", "moor", "ssh", "id_ed25519")
	wantBlock(t, block, key)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); !strings.HasPrefix(lines[len(lines)-1], "Now type ssh t") {
		t.Errorf("ssh-config ended with %q, want what to type next", out)
	}
	pub := wantKeyPair(t, key)

	if _, errText, code := runIn(t, home, "ssh-config"); code != 0 {
		t.Fatalf("a second ssh-config exited %d: %s", code, errText)
	}
	second, _ := os.ReadFile(conf)
	if string(second) != got {
		t.Errorf("a second run changed the file:\n%s\nwant\n%s", second, got)
	}
	again, _ := os.ReadFile(key + ".pub")
	if !bytes.Equal(again, pub) {
		t.Error("a second run made a new key")
	}
}

func wantBlock(t *testing.T, block, key string) {
	t.Helper()
	for _, want := range []string{
		"Host *.moor\n", " ssh --stdio %h\n", "  IdentityFile \"" + key + "\"\n", "  IdentitiesOnly yes\n", "  User rootless\n",
		"  StrictHostKeyChecking no\n", "  UserKnownHostsFile /dev/null\n",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("the block lacks %q:\n%s", want, block)
		}
	}
	if !strings.HasPrefix(block, sshBegin+"\n") || !strings.HasSuffix(block, sshEnd+"\n") {
		t.Errorf("the block is not between its markers:\n%s", block)
	}
}

// wantKeyPair gives the public half of the pair at key, whose private half only its owner may read.
func wantKeyPair(t *testing.T, key string) []byte {
	t.Helper()
	if st, err := os.Stat(key); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the private key: %v %v, want mode 600", st, err)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil || !strings.HasPrefix(string(pub), "ssh-ed25519 ") {
		t.Fatalf("the public key: %q %v", pub, err)
	}
	return pub
}

// --print shows the block and writes nothing, not even a key or the .ssh folder.
func TestSSHConfigPrintWritesNothing(t *testing.T) {
	home := t.TempDir()
	out, errText, code := runIn(t, home, "ssh-config", "--print")
	if code != 0 || !strings.Contains(out, sshBegin+"\n") || !strings.Contains(out, "Host *.moor") {
		t.Fatalf("ssh-config --print: %d %q %q", code, out, errText)
	}
	var made []string
	_ = filepath.WalkDir(home, func(p string, _ fs.DirEntry, _ error) error {
		if p != home {
			made = append(made, p)
		}
		return nil
	})
	if len(made) > 0 {
		t.Errorf("--print wrote %v", made)
	}
}

// A config file made by ssh-config is the person's alone.
func TestSSHConfigMakesAMissingConfigWithMode600(t *testing.T) {
	home := t.TempDir()
	if _, errText, code := runIn(t, home, "ssh-config"); code != 0 {
		t.Fatalf("ssh-config exited %d: %s", code, errText)
	}
	st, err := os.Stat(filepath.Join(home, ".ssh", "config"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the made config: %v %v, want mode 600", st, err)
	}
}

// The carrier says in one line on stderr, and exit 1, that nobody is signed in.
func TestSSHStdioWithNoSignInNamesMoorLogin(t *testing.T) {
	_, errText, code := runIn(t, t.TempDir(), "ssh", "--stdio", "t12.moor")
	if code != 1 || errText != "moor: not signed in, run moor login\n" {
		t.Fatalf("got %d %q", code, errText)
	}
}
