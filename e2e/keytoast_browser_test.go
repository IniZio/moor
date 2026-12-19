//go:build browser

package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// A person adds a key with a name the repository's Keys tab refuses. The refusal's toast shows, and the row stays open
// with what they typed. MOOR_E2E_SHOTS, when set, names the folder the screenshot goes to.
func TestARefusedKeyNameOnTheKeysTabShowsItsToast(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "a.yaml"), []byte("name: a\non:\n  workflow_dispatch:\nprompt: p\n"), 0o644))
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}
	pt.start(t)
	pt.call(t, http.MethodPut, "/api/repositories/github.com/example-org/shop-web/spec", map[string]any{"base": 0, "text": "# Settings for example-org/shop-web\n"}, nil)
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	session := "keytoast-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("set", "viewport", "1280", "800")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/repositories/github.com/example-org/shop-web/keys?add")
	ab("fill", ".mo-st-addrow input[name=name]", "Maps API")
	ab("fill", ".mo-st-addrow input[name=value]", "s3cr3t")
	ab("click", "button[form=addkey]")
	const want = "A key's name is lower-case letters, digits, dots, dashes or underscores."
	toast := func() string {
		var s string
		must(t, json.Unmarshal([]byte(ab("eval", `document.querySelector("#notes:popover-open .os-toast-text")?.textContent ?? ""`)), &s))
		return s
	}
	if !waitFor(10*time.Second, func() bool { return toast() == want }) {
		t.Fatalf("the toast shown reads %q, want %q", toast(), want)
	}
	if tone := ab("eval", `document.querySelector("#notes .os-toast").dataset.tone`); tone != `"warn"` {
		t.Errorf("a name the person can fix gets the %s tone, want warn", tone)
	}
	if typed := ab("eval", `document.querySelector(".mo-st-addrow input[name=name]").value`); typed != `"Maps API"` {
		t.Errorf("the open row holds %s after the refusal", typed)
	}
	ab("screenshot", filepath.Join(shots, "repo-keys-error-bad-name-1280.png"))
}
