package e2e

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A person's ssh, through moor ssh --stdio, into a Box that never held a relay runs on when the exec that carries it
// dies partway through its output: the same ssh process gets every line once, and what is typed after the cut arrives.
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
	c.host = "api.moor"
	linesAcrossACut(t, c, box)
	t.Logf("the Box holds %q", strings.Fields(mustRun(t, "docker", "exec", box, "sh", "-c", "ls $HOME/.moor")))
	deleteBoxAPI(t, l)
	l.cancel(t)
}

// linesAcrossACut runs one ssh that prints numbered lines, then waits for a word and prints it. The exec dies once the
// first hundred are read, with more left than every buffer on the way holds.
func linesAcrossACut(t *testing.T, c *sshClient, box string) {
	t.Helper()
	const count = 3_000_000
	run := c.ssh(c.host, fmt.Sprintf("seq 1 %d; read w; echo got $w", count))
	in, err := run.StdinPipe()
	must(t, err)
	out, err := run.StdoutPipe()
	must(t, err)
	var said strings.Builder
	run.Stderr = &said
	must(t, run.Start())
	t.Cleanup(func() { _ = run.Process.Kill() })
	lines := bufio.NewScanner(out)
	for n := 1; n <= count; n++ {
		if !lines.Scan() || lines.Text() != fmt.Sprint(n) {
			_ = run.Wait()
			t.Fatalf("line %d came as %q, %v; ssh said %q", n, lines.Text(), lines.Err(), said.String())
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
	if want := "moor: reconnecting to api.moor…\nmoor: reconnected\n"; said.String() != want {
		t.Fatalf("ssh said %q, want one cut: %q", said.String(), want)
	}
	t.Logf("one ssh process, lines 1 to %d once each; it said %q", count, said.String())
}
