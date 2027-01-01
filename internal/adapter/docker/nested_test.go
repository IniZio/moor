package docker

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// nodeImage's Node reads only its own roots and NODE_EXTRA_CA_CERTS, never the system store.
const nodeImage = "node:24.22.1-alpine@sha256:06d7adf3e0ef61a13f1d28682726366f97a15aa1888c934d3ecec86c33918b53"

// nestedExec checks a process docker exec starts in a running container trusts the proxy and yields to the Box's
// Docker under memory pressure as its first process does.
func nestedExec(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run -d -q --name exec-ca "+nodeImage+" sleep infinity >/dev/null && "+
		"docker exec exec-ca node -e 'fetch(\"https://registry.npmjs.org/minimatch\").then(r => console.log(r.status))' 2>&1; "+
		"docker exec -e JAVA_TOOL_OPTIONS=-Dmine=1 exec-ca env | grep -E '^(NODE_EXTRA_CA_CERTS|JAVA_TOOL_OPTIONS)=' | sort; "+
		"docker exec exec-ca cat /proc/self/oom_score_adj; "+
		"docker rm -f exec-ca >/dev/null")
	want := "200\nJAVA_TOOL_OPTIONS=-Dmine=1 -Djavax.net.ssl.trustStore=/usr/local/share/moor/bundle.p12 " +
		"-Djavax.net.ssl.trustStorePassword=changeit -Djavax.net.ssl.trustStoreType=PKCS12\n" +
		"NODE_EXTRA_CA_CERTS=/usr/local/share/ca-certificates/moor-proxy.crt\n800"
	if err != nil || out != want {
		t.Fatalf("a Node fetch, the CA variables and the oom score in docker exec: %v:\n%s\nwant:\n%s", err, out, want)
	}
}

func nested(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, `mkdir -p /workspace/nested && docker run --rm -u "$(id -u):$(id -g)" -v /workspace/nested:/out `+
		nestedImage+` -s -o /out/page -w '%{http_code}' https://registry.npmjs.org/`)
	if err != nil || !strings.HasSuffix(out, "200") {
		t.Fatalf("nested fetch: %v: %s", err, out)
	}
	if owner := sh(t, "docker", "exec", d.name(task, string(Box)), "stat", "-c", "%u", "/workspace/nested/page"); owner != DefaultBoxUID {
		t.Fatalf("the nested container's file is owned by %s outside the namespace, want %s", owner, DefaultBoxUID)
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
