package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A person makes a Box of their own, gets in with ssh api.moor through the block moor ssh-config wrote, runs a command
// and reads its output, then deletes the Box.
func TestAPersonEntersTheirHeldBoxWithSSHByItsName(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("make Box api: %s", resp.Status)
	}
	waitHeldBox(t, l, "Mia", "api", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	c.host = "api.moor"
	out, err := c.ssh(c.host, "echo hi from $(hostname)").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "hi from ") {
		t.Errorf("ssh api.moor 'echo hi': %v %q", err, out)
	}
	t.Logf("ssh api.moor 'echo hi': %q", out)
	del, err := http.NewRequest(http.MethodDelete, portal+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete Box api: %s", resp.Status)
	}
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, portal, "api") == "-" })
	l.cancel(t)
}

// waitHeldBox waits three minutes for the held Box name of owner to be running, as ready says. When the wait runs out it
// fails with what the Box itself says holds it back: box-ready asked to explain, and the tail of the Box's log. Without
// them the failure names no missing ready file or daemon, and the next person has only a timeout to go on.
func waitHeldBox(t *testing.T, l *lazyTask, owner domain.Person, name string, ready func() bool) {
	t.Helper()
	const limit = 3 * time.Minute
	if waitFor(limit, ready) {
		return
	}
	b, err := l.db.BoxNamed(context.Background(), owner, domain.BoxName(name))
	if err != nil {
		t.Fatalf("timed out after %s waiting for Box %s running; its container is unknown: %v", limit, name, err)
	}
	box := l.prefix + "-" + string(b.Key) + "-box"
	why, _ := runCmd("docker", "exec", "-e", "BOX_READY_WHY=1", box, "box-ready")
	logs, _ := runCmd("docker", "logs", "--tail", "40", box)
	t.Fatalf("timed out after %s waiting for Box %s running\n%s box-ready says: %s\n%s log tail:\n%s", limit, name, box, why, box, logs)
}

// heldSSHName is the ssh name the list gives the held Box name, empty for none, or - when it is not listed.
func heldSSHName(t *testing.T, portal, name string) string {
	t.Helper()
	resp, err := http.Get(portal + "/api/boxes")
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Boxes []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			SSH  string `json:"ssh"`
		}
	}
	must(t, json.NewDecoder(resp.Body).Decode(&got))
	for _, b := range got.Boxes {
		if b.ID != 0 && b.Name == name {
			return b.SSH
		}
	}
	return "-"
}
