//go:build browser

package e2e

import (
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// A person adds a key on a repository's Keys tab and deletes it again. The Keys count in the tab strip, in the top bar
// and in the phone row alike, follows each change without a reload.
func TestTheKeysTabCountFollowsAnAddAndADelete(t *testing.T) {
	pt := &portal{bin: build(t, t.TempDir(), "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	pt.call(t, http.MethodPut, "/api/repositories/github.com/example-org/shop-web/spec", map[string]any{"base": 0, "text": "# Settings for example-org/shop-web\n"}, nil)
	session := "keycount-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	counts := func() string {
		return ab("eval", `[...document.querySelectorAll(".os-tabs-tab[href$='/keys']")].map(a => a.querySelector(".os-tabs-count")?.textContent ?? "none").join(" ")`)
	}
	settles := func(want string) {
		t.Helper()
		if !waitFor(10*time.Second, func() bool { return counts() == want }) {
			t.Fatalf("the Keys tabs count %s, want %s", counts(), want)
		}
	}
	ab("set", "viewport", "1280", "800")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/repositories/github.com/example-org/shop-web/keys?add")
	settles(`"none none"`)
	ab("fill", ".mo-st-addrow input[name=name]", "maps-api")
	ab("fill", ".mo-st-addrow input[name=value]", "s3cr3t")
	ab("click", "button[form=addkey]")
	settles(`"1 1"`)
	ab("eval", "window.confirm = () => true")
	ab("click", "tr[data-key=maps-api] [popovertarget]")
	ab("click", "tr[data-key=maps-api] [data-tone=danger]")
	settles(`"none none"`)
}
