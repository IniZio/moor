package docker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// yarnProject is a Yarn 4 project with one small dependency, so an install fetches one package through the proxy.
const yarnProject = `set -e
d=$(mktemp -d) && cd "$d"
printf '{"name":"t","private":true,"packageManager":"yarn@4.18.1","dependencies":{"is-number":"7.0.0"}}' >package.json
: >yarn.lock
corepack enable
`

// TestAYarn4InstallInTheBoxGoesThroughTheProxyWithNoSettingOfTheRepository shows Yarn 4, which ignores HTTPS_PROXY,
// gets the Box's proxy from the variables the entry script sets, as a shell of the agent has them.
func TestAYarn4InstallInTheBoxGoesThroughTheProxyWithNoSettingOfTheRepository(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "yarn", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t, "repo.yarnpkg.com", "registry.yarnpkg.com")
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatal(err)
	}
	t.Run("the Box sets the Yarn variables to its proxies", func(t *testing.T) { yarnVariables(t, d, key.Task) })
	t.Run("Yarn reads both proxies from the Box's environment", func(t *testing.T) { yarnConfig(t, d, key.Task) })
	t.Run("a yarn install fetches its package through the proxy", func(t *testing.T) { yarnInstall(t, d, key.Task) })
}

func yarnVariables(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, `printf '%s\n%s\n%s\n%s\n' "$HTTPS_PROXY" "$YARN_HTTPS_PROXY" "$HTTP_PROXY" "$YARN_HTTP_PROXY"`)
	f := strings.Split(out, "\n")
	if err != nil || len(f) != 4 || f[0] == "" || f[2] == "" || f[1] != f[0] || f[3] != f[2] {
		t.Fatalf("HTTPS_PROXY, YARN_HTTPS_PROXY, HTTP_PROXY, YARN_HTTP_PROXY: %v: %q, want each Yarn one equal to its proxy", err, out)
	}
}

func yarnConfig(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, yarnProject+`echo "$(yarn config get httpsProxy) $(yarn config get httpProxy)"; echo "$HTTPS_PROXY $HTTP_PROXY"`)
	lines := strings.Split(out, "\n")
	if len(lines) < 2 || err != nil || lines[len(lines)-2] != lines[len(lines)-1] {
		t.Fatalf("yarn config get httpsProxy and httpProxy in a Box: %v:\n%s\nwant the Box's HTTPS_PROXY and HTTP_PROXY", err, out)
	}
}

func yarnInstall(t *testing.T, d *Docker, task domain.TaskID) {
	start := time.Now()
	out, err := inBox(d, task, yarnProject+`yarn install && yarn node -p "require('is-number')(5)"`)
	if err != nil || !strings.HasSuffix(out, "true") {
		t.Fatalf("yarn install in a Box: %v:\n%s\nwant it to end by printing true", err, out)
	}
	t.Logf("yarn install in %s", time.Since(start).Round(time.Second))
}
