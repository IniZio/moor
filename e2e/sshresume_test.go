package e2e

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/IniZio/moor/internal/resume"
)

// A person's ssh into a Box that never held a relay runs on when the exec that carries it dies partway through its
// output: the same ssh process gets every line once, and what is typed after the cut arrives.
func TestBoxSSHResume(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("make Box api: %s", resp.Status)
	}
	waitHeldBox(t, l, "Mia", "api", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	box := l.prefix + "-" + string(b.Key) + "-box"
	if out := mustRun(t, "docker", "exec", box, "sh", "-c", "ls -A $HOME/.moor 2>/dev/null || :"); out != "" {
		t.Fatalf("the Box already holds %q", out)
	}
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	carrier := newResumeCarrier(t, c, portal)
	linesAcrossACut(t, c, carrier, box)
	t.Logf("the Box holds %q", strings.Fields(mustRun(t, "docker", "exec", box, "sh", "-c", "ls $HOME/.moor")))
	deleteBoxAPI(t, l)
	l.cancel(t)
}

// linesAcrossACut runs one ssh that prints cutLines numbered lines, waits for a word, and prints it. The exec dies once
// the first hundred are read, with the rest more than every buffer on the way holds.
func linesAcrossACut(t *testing.T, c *sshClient, carrier *resumeCarrier, box string) {
	t.Helper()
	const cutLines = 3_000_000
	_, port, err := net.SplitHostPort(carrier.ln.Addr().String())
	must(t, err)
	run := c.ssh("-o", "ProxyCommand=none", "-o", "HostName=127.0.0.1", "-p", port, "api.moor", fmt.Sprintf("seq 1 %d; read w; echo got $w", cutLines))
	in, err := run.StdinPipe()
	must(t, err)
	out, err := run.StdoutPipe()
	must(t, err)
	var said strings.Builder
	run.Stderr = &said
	must(t, run.Start())
	t.Cleanup(func() { _ = run.Process.Kill() })
	lines := bufio.NewScanner(out)
	for n := 1; n <= cutLines; n++ {
		if !lines.Scan() || lines.Text() != fmt.Sprint(n) {
			t.Fatalf("line %d came as %q, %v; attaches ended %q; ssh said %q", n, lines.Text(), lines.Err(), carrier.ends(), said.String())
		}
		if n == 100 {
			mustRun(t, "pkill", "-KILL", "-f", "docker exec -i "+box+" sh ")
			t.Logf("killed the runner's exec after line %d", n)
		}
	}
	_, err = io.WriteString(in, "on\n")
	must(t, err)
	if !lines.Scan() || lines.Text() != "got on" || lines.Scan() {
		t.Fatalf("after the lines came %q, want got on and the end", lines.Text())
	}
	if err := run.Wait(); err != nil {
		t.Fatalf("ssh ended %v: %s", err, said.String())
	}
	<-carrier.done
	ends := carrier.ends()
	if len(ends) < 2 || ends[len(ends)-1] != "<nil>" {
		t.Fatalf("the attaches ended %q, want a cut, then a clean end", ends)
	}
	t.Logf("one ssh process, lines 1 to %d once each, attaches ended %q", cutLines, ends)
}

// resumeCarrier carries the one connection ssh makes to ln to the Box api.moor in a resume.Session, redialling the
// portal after each cut, as a moor ssh that resumes does.
type resumeCarrier struct {
	ln     net.Listener
	url    string
	signer ssh.Signer
	ended  []string
	done   chan struct{}
}

func newResumeCarrier(t *testing.T, c *sshClient, portal string) *resumeCarrier {
	t.Helper()
	key := filepath.Join(filepath.Dir(filepath.Dir(c.conf)), ".config", "moor", "ssh", "id_ed25519")
	priv, err := os.ReadFile(key)
	must(t, err)
	signer, err := ssh.ParsePrivateKey(priv)
	must(t, err)
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	k := &resumeCarrier{ln: ln, signer: signer, done: make(chan struct{})}
	k.url = "ws" + strings.TrimPrefix(portal, "http") + "/api/ssh/api.moor?" + url.Values{"key": {pub}, "resume": {"1"}}.Encode()
	go k.carry()
	return k
}

// ends is how each attach ended so far, read once ssh or the carrier is done.
func (k *resumeCarrier) ends() []string {
	select {
	case <-k.done:
		return k.ended
	case <-time.After(10 * time.Second):
		return []string{"still attached"}
	}
}

func (k *resumeCarrier) carry() {
	defer close(k.done)
	conn, err := k.ln.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	var attach uint64
	s := resume.NewSession(resume.NewID(), resume.Config{Ping: 15 * time.Second, Silence: 45 * time.Second, Proof: func(id resume.ID) []byte {
		attach++
		p, _ := resume.Prove(k.signer, id, attach, "api.moor")
		return p
	}})
	go func() { _, _ = io.Copy(s, conn); _ = s.Close() }()
	out := make(chan struct{})
	go func() { _, _ = io.Copy(conn, s); _ = conn.Close(); close(out) }()
	for range 5 {
		err := k.attach(s)
		k.ended = append(k.ended, fmt.Sprint(err))
		if err == nil {
			<-out
			return
		}
	}
}

func (k *resumeCarrier) attach(s *resume.Session) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, _, err := websocket.Dial(ctx, k.url, nil)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	c.SetReadLimit(1 << 20)
	t := websocket.NetConn(ctx, c, websocket.MessageBinary)
	first := make([]byte, len(resume.Banner))
	if _, err := io.ReadFull(t, first); err != nil || string(first) != resume.Banner {
		_ = c.CloseNow()
		return fmt.Errorf("the far end opened with %q: %w", first, err)
	}
	return s.Attach(t) //nolint:wrapcheck // the test reads the session's own error
}
