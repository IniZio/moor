package e2e

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sshIntoBox is a person signed in who runs moor ssh-config once, and then the real OpenSSH client, through moor ssh
// --stdio, the portal and the runner's link, reaching the running Box box's own SSH server: a command gives its output
// and exit status, a shell starts in /workspace, scp and sftp move a file, and -L forwards a port.
func sshIntoBox(t *testing.T, l *lazyTask, box string) {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Errorf("this step runs the OpenSSH client: %v", err)
		return
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	conf := filepath.Join(home, ".config")
	must(t, os.MkdirAll(filepath.Join(conf, "moor"), 0o700))
	must(t, os.WriteFile(filepath.Join(conf, "moor", "session.json"), []byte(`{"portal":"`+headerProxy(t, l.pt.addr, "Mia")+`"}`), 0o600))
	env := append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+conf)
	cmd := func(name string, args ...string) *exec.Cmd {
		c := exec.Command(name, args...)
		c.Env, c.Dir = env, dir
		return c
	}
	if out, err := cmd(build(t, "cmd/moor"), "ssh-config").CombinedOutput(); err != nil {
		t.Errorf("moor ssh-config: %v: %s", err, out)
		return
	}
	sshConf := filepath.Join(home, ".ssh", "config")
	host := "t" + string(l.id) + "-" + box + ".moor"
	ssh := func(args ...string) *exec.Cmd { return cmd("ssh", append([]string{"-F", sshConf}, args...)...) }

	out, err := ssh(host, "echo hi from $(hostname); exit 7").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.Contains(string(out), "hi from ") {
		t.Errorf("ssh %s 'echo; exit 7': %v %q, want its line and exit 7", host, err, out)
		return
	}
	t.Logf("ssh %s 'echo hi; exit 7': exit %d, %q", host, exit.ExitCode(), out)
	if out, err := ssh(host, "echo again").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "again" {
		t.Errorf("a second ssh: %v %q", err, out)
	}
	if out := mustRun(t, "docker", "exec", l.name("box-"+box), "sh", "-c", "wc -l <$HOME/.ssh/authorized_keys"); strings.TrimSpace(out) != "2" {
		t.Errorf("after two connects the Box holds %s keys, want the task's and the person's", out)
	}

	shell := ssh("-tt", host)
	shell.Stdin = strings.NewReader("pwd\nexit 0\n")
	if out, err := shell.CombinedOutput(); err != nil || !strings.Contains(string(out), "/workspace") {
		t.Errorf("ssh -tt %s with pwd: %v %q, want /workspace", host, err, out)
	}

	local := filepath.Join(dir, "note.txt")
	must(t, os.WriteFile(local, []byte("carried\n"), 0o644))
	for _, flags := range [][]string{{"-O"}, nil} {
		args := append(append([]string{"-F", sshConf}, flags...), local, host+":/workspace/note.txt")
		if out, err := cmd("scp", args...).CombinedOutput(); err != nil {
			t.Errorf("scp %v: %v %s", flags, err, out)
		}
	}
	sftp := cmd("sftp", "-F", sshConf, "-b", "-", host)
	sftp.Stdin = strings.NewReader("get /workspace/note.txt " + filepath.Join(dir, "back.txt") + "\n")
	if out, err := sftp.CombinedOutput(); err != nil {
		t.Errorf("sftp get: %v %s", err, out)
	} else if b, _ := os.ReadFile(filepath.Join(dir, "back.txt")); string(b) != "carried\n" {
		t.Errorf("sftp brought back %q", b)
	}

	port := freeAddr(t)
	fwd := ssh("-N", "-L", port+":127.0.0.1:2222", host)
	must(t, fwd.Start())
	t.Cleanup(func() { _ = fwd.Process.Kill(); _ = fwd.Wait() })
	var banner string
	eventually(t, 30*time.Second, "the forwarded port answers", func() bool {
		c, err := net.DialTimeout("tcp", port, time.Second)
		if err != nil {
			return false
		}
		defer func() { _ = c.Close() }()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		banner, _ = bufio.NewReader(c).ReadString('\n')
		return strings.HasPrefix(banner, "SSH-2.0-")
	})
}

// headerProxy is the portal as a sign-in proxy in front of it shows it: every request is person's.
func headerProxy(t *testing.T, addr, person string) string {
	t.Helper()
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(userHeader, person)
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
