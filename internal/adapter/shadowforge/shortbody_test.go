package shadowforge_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

// A push whose body ends before its Content-Length gets an answer, and leaves no git http-backend behind.
func TestAPushWhoseBodyEndsEarlyLeavesNoBackendRunning(t *testing.T) {
	dir := t.TempDir()
	g, err := shadowforge.SeedGit(t.Context(), dir, forge(t), token)
	if err != nil {
		t.Fatal(err)
	}
	returned := make(chan struct{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		g.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	t.Cleanup(func() { killBackends(t, dir) })

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	body := "0000"
	head := "POST /acme/shop.git/git-receive-pack HTTP/1.1\r\nHost: " + ln.Addr().String() +
		"\r\nContent-Type: application/x-git-receive-pack-request\r\nContent-Length: 100\r\n\r\n"
	if _, err := conn.Write([]byte(head + body)); err != nil {
		t.Fatal(err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	status, _ := bufio.NewReader(conn).ReadString('\n')
	t.Logf("first line of the answer: %q", strings.TrimSpace(status))

	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Errorf("the handler did not return within 5s of the body ending at 4 of its 100 bytes")
	}
	time.Sleep(time.Second)
	if left := backends(dir); len(left) > 0 {
		t.Errorf("git http-backend still runs a second later: %s", strings.Join(left, "; "))
	}
}

// backends are the git http-backend processes serving dir, each as "pid state cpu-ticks".
func backends(dir string) []string {
	var out []string
	procs, _ := filepath.Glob("/proc/[0-9]*")
	for _, p := range procs {
		exe, err := os.Readlink(p + "/exe")
		if err != nil || filepath.Base(exe) != "git-http-backend" {
			continue
		}
		env, err := os.ReadFile(p + "/environ")
		if err != nil || !strings.Contains(string(env), "GIT_PROJECT_ROOT="+dir+"\x00") {
			continue
		}
		stat, _ := os.ReadFile(p + "/stat")
		f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		out = append(out, filepath.Base(p)+" state "+f[0]+" utime+stime "+f[11]+"+"+f[12])
	}
	return out
}

// killBackends ends what backends finds, and the git receive-pack each started, so the test leaves nothing running.
func killBackends(t *testing.T, dir string) {
	for _, b := range backends(dir) {
		pid, _ := strconv.Atoi(strings.Fields(b)[0])
		kids, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/task/" + strconv.Itoa(pid) + "/children")
		for _, k := range strings.Fields(string(kids)) {
			if c, err := strconv.Atoi(k); err == nil && c > 0 {
				_ = syscall.Kill(c, syscall.SIGKILL)
			}
		}
		if pid > 0 {
			t.Logf("killing git http-backend %d", pid)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// A push lands whether its body comes with a length or chunked.
func TestAPushLandsWithALengthOrChunked(t *testing.T) {
	for _, c := range []struct {
		name    string
		chunked bool
	}{{"with a length", false}, {"chunked", true}} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTry(t)
			dir, commit := work(t, tr, "try/fix")
			code, answer := sendPush(t, tr.shadow, pushBody(t, dir, commit, "refs/heads/try/fix"), c.chunked)
			if code != http.StatusOK || !strings.Contains(answer, "ok refs/heads/try/fix") {
				t.Errorf("the push was answered %d %q, want 200 and the branch taken", code, answer)
			}
			if got := head(t, tr.shadow, "refs/heads/try/fix"); got != commit {
				t.Errorf("the copy has try/fix at %q, want %s", got, commit)
			}
		})
	}
}

// pushBody is the receive-pack body that creates ref at commit, with the objects of dir that origin/main lacks.
func pushBody(t *testing.T, dir, commit, ref string) []byte {
	t.Helper()
	cmd := exec.Command("git", "pack-objects", "--stdout")
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(mustGit(t, dir, "rev-list", "--objects", "HEAD", "^origin/main")+"\n")
	pack, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("0", 40) + " " + commit + " " + ref + "\x00report-status"
	return append([]byte(fmt.Sprintf("%04x%s0000", len(line)+4, line)), pack...)
}

// sendPush posts body to the receive-pack of the repository at url, chunked when asked, and gives the answer's
// status and body.
func sendPush(t *testing.T, url string, body []byte, chunked bool) (int, string) {
	t.Helper()
	var r io.Reader = bytes.NewReader(body)
	if chunked {
		r = io.MultiReader(r)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/git-receive-pack", r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}
