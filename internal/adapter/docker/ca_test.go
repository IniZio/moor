package docker

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	pythonImage = "python:3.13-slim@sha256:168d3a5d10f2152f8e8d77b6843ac82c22a846cfefeef7afdf9aa630404e82a7"
	gitImage    = "alpine/git:latest@sha256:27279f417b0d0f6267fe22468fb12ecc2dd84783e6b44a6642d1c31f61e174b7"
	javaImage   = "eclipse-temurin:21-jdk@sha256:c861c938f5ca89b5f2c22ac53d1dc270a1b029bace4fbccb6aa7966d569656d0"
	// trustedURL is on a host the Box egress proxy always intercepts, so a client that reaches it trusts the proxy's CA.
	trustedURL = "https://api.github.com/zen"
)

// pyFetch prints the status of trustedURL, fetched with Python's own TLS settings.
const pyFetch = `python -c 'import urllib.request as u; print("status", u.urlopen("` + trustedURL + `").status)'`

func TestEveryNestedContainerAndBuildStepTrustsTheProxyCA(t *testing.T) {
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "t1", Run: 1, Gen: 1}
	github := map[string]any{"name": "github", "hosts": []string{"api.github.com"}, "allow": []string{"GET /zen"}}
	git := map[string]any{"name": "git", "hosts": []string{"github.com"}, "allow": []string{"GET /*/*/info/refs", "POST /*/*/git-upload-pack"}}
	portal, _ := portalWith(t, map[string]any{"version": 1, "rules": append(registry(boxAllow...), github, git)})
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", TaskToken: "task.t"}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatalf("up: %v", err)
	}
	t.Run("a container reaches an intercepted host", func(t *testing.T) { containerTrusts(t, d, key.Task) })
	t.Run("a container's fetch from a host open to every request is decrypted", func(t *testing.T) { openHostDecrypted(t, d, key.Task) })
	t.Run("a container lists a repository's refs through a path line", func(t *testing.T) { lsRemoteThroughPathLine(t, d, key.Task) })
	t.Run("update-ca-certificates in a container keeps the CA", func(t *testing.T) { updateInRun(t, d, key.Task) })
	t.Run("a build step trusts the CA and leaves the base's bundle", func(t *testing.T) { buildStepTrusts(t, d, key.Task) })
	t.Run("Java trusts the CA", func(t *testing.T) { javaTrusts(t, d, key.Task) })
	t.Run("an image whose CA update fails starts with one log line", func(t *testing.T) { failedUpdateStarts(t, d, key.Task) })
	if err := d.Down(context.Background(), key); err != nil {
		t.Errorf("down: %v", err)
	}
}

func containerTrusts(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run -q --rm "+nestedImage+" -sS -v -o /dev/null -w 'code %{http_code}\\n' "+trustedURL+" 2>&1")
	if err != nil || !strings.Contains(out, "issuer: CN=Task proxy") || !strings.Contains(out, "code 200") {
		t.Fatalf("a nested curl to the intercepted host, want the proxy's certificate and 200: %v:\n%s", err, out)
	}
}

func openHostDecrypted(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run -q --rm "+nestedImage+" -sS -v -o /dev/null -w 'code %{http_code}\n' https://registry.npmjs.org/left-pad 2>&1")
	if err != nil || !strings.Contains(out, "issuer: CN=Task proxy") || !strings.Contains(out, "code 200") {
		t.Fatalf("a nested curl to the registry, want the proxy's certificate and 200: %v:\n%s", err, out)
	}
}

func lsRemoteThroughPathLine(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run -q --rm "+gitImage+" ls-remote https://github.com/EnterpriseDB/mysql_fdw 2>&1")
	if err != nil || !strings.Contains(out, "refs/tags/REL-2_9_3") {
		t.Fatalf("git ls-remote in a container: %v:\n%s", err, out)
	}
	out, err = inBox(d, task, "docker run -q --rm "+nestedImage+" -sS -v -o /dev/null -w 'code %{http_code}\n' 'https://github.com/EnterpriseDB/mysql_fdw/info/refs?service=git-upload-pack' 2>&1")
	if err != nil || !strings.Contains(out, "issuer: CN=Task proxy") || !strings.Contains(out, "code 200") {
		t.Fatalf("a nested curl to the refs, want the proxy's certificate and 200: %v:\n%s", err, out)
	}
}

func updateInRun(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run -q --rm "+pythonImage+` sh -c "update-ca-certificates >/dev/null && `+strings.ReplaceAll(pyFetch, `"`, `\"`)+`"`)
	if err != nil || out != "status 200" {
		t.Fatalf("update-ca-certificates, then a fetch, in a container: %v:\n%s", err, out)
	}
}

func buildStepTrusts(t *testing.T, d *Docker, task domain.TaskID) {
	line := "mkdir -p /tmp/cabuild && cat > /tmp/cabuild/Dockerfile <<'EOF'\n" +
		"FROM " + pythonImage + "\n" +
		"RUN update-ca-certificates >/dev/null && " + pyFetch + "\n" +
		"EOF\n" +
		"docker build -q --no-cache -t ca-built /tmp/cabuild >/dev/null && " +
		"docker create -q --name ca-base " + pythonImage + " >/dev/null && docker create --name ca-built ca-built >/dev/null && " +
		"for c in ca-base ca-built; do docker cp $c:/etc/ssl/certs/ca-certificates.crt - | tar -xO | sha256sum; done; " +
		"docker export ca-built | tar -t | grep moor; " +
		"docker rm ca-base ca-built >/dev/null; docker rmi ca-built >/dev/null"
	out, err := inBox(d, task, line)
	sums := strings.Split(out, "\n")
	if err != nil || len(sums) != 2 || sums[0] != sums[1] {
		t.Fatalf("a build step that runs update-ca-certificates and fetches, then the base and built images' bundles and moor files: %v:\n%s", err, out)
	}
}

func javaTrusts(t *testing.T, d *Docker, task domain.TaskID) {
	line := "cat > /tmp/fetch.jsh <<'EOF'\n" +
		"var c = (javax.net.ssl.HttpsURLConnection) java.net.URI.create(\"" + trustedURL + "\").toURL().openConnection();\n" +
		"System.out.println(\"status \" + c.getResponseCode());\n" +
		"/exit\n" +
		"EOF\n" +
		"docker run -q --rm -v /tmp/fetch.jsh:/fetch.jsh " + javaImage + " jshell -q /fetch.jsh 2>/dev/null"
	out, err := inBox(d, task, line)
	if err != nil || !strings.HasSuffix(out, "status 200") {
		t.Fatalf("jshell's fetch: %v:\n%s", err, out)
	}
}

func failedUpdateStarts(t *testing.T, d *Docker, task domain.TaskID) {
	line := "mkdir -p /tmp/cabroken && cat > /tmp/cabroken/Dockerfile <<'EOF'\n" +
		"FROM " + pythonImage + "\n" +
		"RUN ln -sf /bin/false /usr/sbin/update-ca-certificates\n" +
		"EOF\n" +
		"docker build -q -t ca-broken /tmp/cabroken >/dev/null && touch /tmp/moor-runc.log && before=$(wc -l < /tmp/moor-runc.log) && " +
		"docker run -q --rm ca-broken echo started; tail -n +$((before + 1)) /tmp/moor-runc.log; docker rmi ca-broken >/dev/null"
	out, err := inBox(d, task, line)
	lines := strings.Split(out, "\n")
	if err != nil || len(lines) != 2 || lines[0] != "started" || !strings.Contains(lines[1], "starts without the proxy CA: update-ca-certificates exited 1") {
		t.Fatalf("a container whose update command fails, then the wrapper's log: %v:\n%s", err, out)
	}
}
