package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const relayTestKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

// talkingRelay stands for ssh-relay: it says its arguments, then echoes.
const talkingRelay = "#!/bin/sh\necho \"relay $1 $2 $3\"\nexec cat\n"

// sshBox puts on the PATH a docker whose exec runs in a home folder of this host, and a socat that stands for the Box's
// SSH server. It gives that home.
func sshBox(t *testing.T) string {
	t.Helper()
	bin, home := t.TempDir(), t.TempDir()
	for name, script := range map[string]string{
		"docker": "#!/bin/sh\n[ \"$1 $2\" = 'exec -i' ] || exit 9\nshift 3\nHOME='" + home + "' exec \"$@\"\n",
		"socat":  "#!/bin/sh\necho SSH-2.0-box\nexec cat\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "authorized_keys"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home
}

// farLine opens an ssh with d and gives the first line its far end says.
func farLine(t *testing.T, d *Docker, resume bool) string {
	t.Helper()
	s, err := d.SSH(context.Background(), "t1", domain.MainBox, relayTestKey, resume)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer func() { _ = s.Close() }()
	var line []byte
	for b := make([]byte, 1); ; {
		if _, err := s.Read(b); err != nil {
			t.Errorf("after %q: %v", line, err)
			return ""
		}
		if b[0] == '\n' {
			return string(line)
		}
		line = append(line, b[0])
	}
}

func relayDocker(t *testing.T, relay string) *Docker {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-ssh", SSHRelay: []byte(relay)})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func relayFilesIn(t *testing.T, home string) []string {
	t.Helper()
	got, err := filepath.Glob(filepath.Join(home, ".moor", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAResumableSSHCopiesTheRelayInOnceEvenWhenManyOpenAtOnce(t *testing.T) {
	home := sshBox(t)
	d := relayDocker(t, talkingRelay)
	var wg sync.WaitGroup
	lines := make([]string, 8)
	for i := range lines {
		wg.Go(func() { lines[i] = farLine(t, d, true) })
	}
	wg.Wait()
	files := relayFilesIn(t, home)
	if len(files) != 1 {
		t.Fatalf("the Box holds %q, want the relay alone", files)
	}
	for _, l := range lines {
		if want := "relay attach -socket " + files[0] + ".sock"; l != want {
			t.Errorf("the far end said %q, want %q", l, want)
		}
	}
	if b, err := os.ReadFile(files[0]); err != nil || string(b) != talkingRelay {
		t.Errorf("the relay in the Box is %q, %v", b, err)
	}
}

func TestANewRelayGetsAFileAndSocketOfItsOwn(t *testing.T) {
	home := sshBox(t)
	first := farLine(t, relayDocker(t, talkingRelay), true)
	second := farLine(t, relayDocker(t, talkingRelay+"# next\n"), true)
	if files := relayFilesIn(t, home); len(files) != 2 || first == second {
		t.Errorf("two relays gave %q and %q with files %q, want each its own", first, second, files)
	}
}

func TestAnSSHIsPlainWhenNotAskedToResumeOrNoRelayCanRun(t *testing.T) {
	for name, c := range map[string]struct {
		relay  string
		resume bool
		spoil  func(t *testing.T, home string)
	}{
		"not asked":             {relay: talkingRelay},
		"built without a relay": {resume: true},
		"the relay fails":       {relay: "#!/bin/sh\nexit 1\n", resume: true},
		"the copy fails": {relay: talkingRelay, resume: true, spoil: func(t *testing.T, home string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(home, ".moor"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			home := sshBox(t)
			if c.spoil != nil {
				c.spoil(t, home)
			}
			if got := farLine(t, relayDocker(t, c.relay), c.resume); !strings.HasPrefix(got, "SSH-2.0-") {
				t.Errorf("the far end said %q, want the SSH server", got)
			}
		})
	}
}
