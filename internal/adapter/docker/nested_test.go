package docker

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func nested(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, `mkdir -p /workspace/nested && docker run --rm -u "$(id -u):$(id -g)" -v /workspace/nested:/out `+
		nestedImage+` -s -o /out/page -w '%{http_code}' https://registry.npmjs.org/`)
	if err != nil || !strings.HasSuffix(out, "200") {
		t.Fatalf("nested fetch: %v: %s", err, out)
	}
	if owner := sh(t, "docker", "exec", d.name(task, string(Box)), "stat", "-c", "%u", "/workspace/nested/page"); owner != BoxUID {
		t.Fatalf("the nested container's file is owned by %s outside the namespace, want %s", owner, BoxUID)
	}
}

// nestedHostNetwork checks a container on the inner Docker's host network, such as an Android emulator's, reaches an
// allowed host as a bridged one does: its connections start in rootless Docker's namespace and never cross PREROUTING.
func nestedHostNetwork(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run --rm --network host "+nestedImage+" -sS -m 10 -o /dev/null -w '%{http_code}' https://registry.npmjs.org/")
	if err != nil || out != "200" {
		t.Fatalf("a host-network nested container's fetch of an allowed host: %v: %s, want 200", err, out)
	}
}
