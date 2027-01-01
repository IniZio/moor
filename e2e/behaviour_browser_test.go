//go:build browser

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// A behaviour binds on an element htmx swaps in, once however often the same element is swapped again, and runs its
// cleanup when htmx swaps it out. The editor page that carries the first behaviour needs a git-backed home, so the
// swaps are the page's own htmx.swap with the two styles the portal uses, innerHTML and morph:innerHTML.
func TestABehaviourBindsOnceOnAnElementHtmxSwapsInAndCleansUpWhenItGoes(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "a.yaml"), []byte("name: a\non:\n  workflow_dispatch:\nprompt: p\n"), 0o644))
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}
	pt.start(t)
	session := "behaviour-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/tasks")
	ab("eval", `(() => {
  const log = (window.__probe = []);
  const host = document.createElement('div');
  host.id = 'probe-host';
  document.body.append(host);
  host.innerHTML = '<p id="pre" data-behaviour="probe"></p>';
  moor.behaviour('probe', (el) => { log.push('bind ' + el.id); return () => log.push('cleanup ' + el.id); });
  const swap = (style, html) => htmx.swap(host, html, { swapStyle: style }, { contextElement: host });
  swap('innerHTML', '<p id="a" data-behaviour="probe"></p>');
  swap('morph:innerHTML', '<p id="a" data-behaviour="probe"></p><p id="b" data-behaviour="probe"></p>');
  swap('morph:innerHTML', '<p id="a" data-behaviour="probe"></p>');
  swap('innerHTML', '');
  return 0;
})()`)
	const want = "bind pre,cleanup pre,bind a,bind b,cleanup b,cleanup a"
	var got string
	if !waitFor(10*time.Second, func() bool {
		got = strings.Trim(ab("eval", `window.__probe.join(",")`), `"`)
		return got == want
	}) {
		t.Fatalf("the behaviour's binds and cleanups read %q, want %q", got, want)
	}
}
