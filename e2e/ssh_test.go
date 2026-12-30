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
	c, ok := sshSetUp(t, l, box)
	if !ok || !c.command(t) {
		return
	}
	if out := mustRun(t, "docker", "exec", l.name("box-"+box), "sh", "-c", "wc -l <$HOME/.ssh/authorized_keys"); strings.TrimSpace(out) != "2" {
		t.Errorf("after two connects the Box holds %s keys, want the task's and the person's", out)
	}
	c.shell(t)
	c.files(t)
	c.forward(t)
}

// sshClient runs OpenSSH as a person whose ~/.ssh/config moor ssh-config wrote.
type sshClient struct {
	dir, conf, host string
	env             []string
}

func sshSetUp(t *testing.T, l *lazyTask, box string) (*sshClient, bool) {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Errorf("this step runs the OpenSSH client: %v", err)
		return nil, false
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	conf := filepath.Join(home, ".config")
	must(t, os.MkdirAll(filepath.Join(conf, "moor"), 0o700))
	must(t, os.WriteFile(filepath.Join(conf, "moor", "session.json"), []byte(`{"portal":"`+headerProxy(t, l.pt.addr, "Mia")+`"}`), 0o600))
	c := &sshClient{
		dir: dir, conf: filepath.Join(home, ".ssh", "config"), host: "t" + string(l.id) + "-" + box + ".moor",
		env: append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+conf),
	}
	if out, err := c.cmd(build(t, "cmd/moor"), "ssh-config").CombinedOutput(); err != nil {
		t.Errorf("moor ssh-config: %v: %s", err, out)
		return nil, false
	}
	return c, true
}

func (c *sshClient) cmd(name string, args ...string) *exec.Cmd {
	x := exec.Command(name, args...)
	x.Env, x.Dir = c.env, c.dir
	return x
}

func (c *sshClient) ssh(args ...string) *exec.Cmd {
	return c.cmd("ssh", append([]string{"-F", c.conf}, args...)...)
}

// command runs a command twice, once with a failing exit status, which comes back as ssh's own.
func (c *sshClient) command(t *testing.T) bool {
	t.Helper()
	out, err := c.ssh(c.host, "echo hi from $(hostname); exit 7").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.Contains(string(out), "hi from ") {
		t.Errorf("ssh %s 'echo; exit 7': %v %q, want its line and exit 7", c.host, err, out)
		return false
	}
	t.Logf("ssh %s 'echo hi; exit 7': exit %d, %q", c.host, exit.ExitCode(), out)
	if out, err := c.ssh(c.host, "echo again").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "again" {
		t.Errorf("a second ssh: %v %q", err, out)
	}
	return true
}

func (c *sshClient) shell(t *testing.T) {
	t.Helper()
	shell := c.ssh("-tt", c.host)
	shell.Stdin = strings.NewReader("pwd\nexit 0\n")
	if out, err := shell.CombinedOutput(); err != nil || !strings.Contains(string(out), "/workspace") {
		t.Errorf("ssh -tt %s with pwd: %v %q, want /workspace", c.host, err, out)
	}
}

// files copies a file in with scp in both its protocols and back out with sftp.
func (c *sshClient) files(t *testing.T) {
	t.Helper()
	local := filepath.Join(c.dir, "note.txt")
	must(t, os.WriteFile(local, []byte("carried\n"), 0o644))
	for _, flags := range [][]string{{"-O"}, nil} {
		args := append(append([]string{"-F", c.conf}, flags...), local, c.host+":/workspace/note.txt")
		if out, err := c.cmd("scp", args...).CombinedOutput(); err != nil {
			t.Errorf("scp %v: %v %s", flags, err, out)
		}
	}
	back := filepath.Join(c.dir, "back.txt")
	sftp := c.cmd("sftp", "-F", c.conf, "-b", "-", c.host)
	sftp.Stdin = strings.NewReader("get /workspace/note.txt " + back + "\n")
	if out, err := sftp.CombinedOutput(); err != nil {
		t.Errorf("sftp get: %v %s", err, out)
	} else if b, _ := os.ReadFile(back); string(b) != "carried\n" {
		t.Errorf("sftp brought back %q", b)
	}
}

// forward opens -L to the Box's own SSH server and reads its banner through the forwarded port.
func (c *sshClient) forward(t *testing.T) {
	t.Helper()
	port := freeAddr(t)
	fwd := c.ssh("-N", "-L", port+":127.0.0.1:2222", c.host)
	must(t, fwd.Start())
	t.Cleanup(func() { _ = fwd.Process.Kill(); _ = fwd.Wait() })
	eventually(t, 30*time.Second, "the forwarded port answers", func() bool {
		conn, err := net.DialTimeout("tcp", port, time.Second)
		if err != nil {
			return false
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		banner, _ := bufio.NewReader(conn).ReadString('\n')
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
