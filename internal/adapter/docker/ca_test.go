package docker

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	pythonImage = "python:3.13-slim@sha256:168d3a5d10f2152f8e8d77b6843ac82c22a846cfefeef7afdf9aa630404e82a7"
	gitImage    = "alpine/git:latest@sha256:27279f417b0d0f6267fe22468fb12ecc2dd84783e6b44a6642d1c31f61e174b7"
	javaImage   = "eclipse-temurin:21-jdk@sha256:c861c938f5ca89b5f2c22ac53d1dc270a1b029bace4fbccb6aa7966d569656d0"
	// awsImage is the AWS CLI v2 on Amazon Linux, whose S3 transfers run on the AWS common runtime (CRT).
	awsImage = "amazon/aws-cli:2.43.5@sha256:3919b7efc68a94246b3b602a2dfb80ebfe4335374bce8132ba2f5fea6892e184"
	// trustedURL is on a host the Box egress proxy intercepts, so a client that reaches it trusts the proxy's CA. The
	// test's fake upstream answers for it and for openHost and gitHost, under a CA only the test's proxy image trusts.
	trustedHost = "trust.ca.test"
	trustedURL  = "https://" + trustedHost + "/zen"
	openHost    = "open.ca.test"
	s3Host      = "s3.ca.test"
	gitHost     = "git.ca.test"
	// gitRepo is the fake upstream's one repository, which advertises tag alone.
	gitRepo = "/acme/fdw"
	tag     = "refs/tags/v2.9.3"
)

// upstreamHandler answers the zen and every other path with a 200, and the repository's refs as Git's smart HTTP
// protocol advertises them.
var upstreamHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == gitRepo+"/info/refs" {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = fmt.Fprint(w, pkt("# service=git-upload-pack\n")+"0000"+pkt(strings.Repeat("1", 40)+" "+tag+"\x00side-band-64k\n")+"0000")
		return
	}
	// The CRT's S3 client refuses an object without an ETag.
	w.Header().Set("ETag", `"zen"`)
	_, _ = fmt.Fprint(w, "ok\n")
})

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

// pyFetch prints the status of trustedURL, fetched with Python's own TLS settings.
const pyFetch = `python -c 'import urllib.request as u; print("status", u.urlopen("` + trustedURL + `").status)'`

func TestEveryNestedContainerAndBuildStepTrustsTheProxyCA(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	up := serveUpstream(t, upstreamHandler, trustedHost, openHost, gitHost, s3Host)
	cfg.Images.Proxy = trustingProxy(t, cfg.Prefix, up.ca)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "t1", Run: 1, Gen: 1}
	trusted := map[string]any{"name": "trusted", "hosts": []string{trustedHost}, "allow": []string{"GET /zen"}}
	git := map[string]any{"name": "git", "hosts": []string{gitHost}, "allow": []string{"GET /*/*/info/refs", "POST /*/*/git-upload-pack"}}
	s3 := map[string]any{"name": "s3", "hosts": []string{s3Host}, "allow": []string{"HEAD|GET /acme/*"}}
	portal, _ := portalWith(t, map[string]any{"version": 1, "rules": append(registry(append([]string{openHost}, boxAllow...)...), trusted, git, s3)})
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", TaskToken: "task.t"}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatalf("up: %v", err)
	}
	fwd := upstreamAlias(t, d, key.Task, up, trustedHost, openHost, gitHost, s3Host)
	reaches := func(want string, n int, run func(*testing.T, *Docker, domain.TaskID)) func(*testing.T) {
		return func(t *testing.T) {
			before := up.count(want)
			run(t, d, key.Task)
			if got := up.count(want) - before; got != n {
				t.Errorf("the fake upstream served %q %d times, want %d; it served %q", want, got, n, up.all())
			}
		}
	}
	zen := trustedHost + " /zen"
	t.Run("a container reaches an intercepted host", reaches(zen, 1, containerTrusts))
	t.Run("a container's fetch from a host open to every request is decrypted", reaches(openHost+" /left-pad", 1, openHostDecrypted))
	t.Run("a container lists a repository's refs through a path line", reaches(gitHost+" "+gitRepo+"/info/refs", 2, lsRemoteThroughPathLine))
	t.Run("update-ca-certificates in a container keeps the CA", reaches(zen, 1, updateInRun))
	t.Run("a build step trusts the CA and leaves the base's bundle", reaches(zen, 1, buildStepTrusts))
	t.Run("Java trusts the CA", reaches(zen, 1, javaTrusts))
	t.Run("the AWS CLI's S3 transfer client trusts the CA", func(t *testing.T) { awsTrusts(t, d, key.Task) })
	t.Run("an image whose CA update fails refuses to start and says why", func(t *testing.T) { failedUpdateRefuses(t, d, key.Task) })
	sh(t, "docker", "rm", "-f", fwd)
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
	out, err := inBox(d, task, "docker run -q --rm "+nestedImage+" -sS -v -o /dev/null -w 'code %{http_code}\n' https://"+openHost+"/left-pad 2>&1")
	if err != nil || !strings.Contains(out, "issuer: CN=Task proxy") || !strings.Contains(out, "code 200") {
		t.Fatalf("a nested curl to the registry, want the proxy's certificate and 200: %v:\n%s", err, out)
	}
}

func lsRemoteThroughPathLine(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "docker run -q --rm "+gitImage+" ls-remote https://"+gitHost+gitRepo+" 2>&1")
	if err != nil || !strings.Contains(out, tag) {
		t.Fatalf("git ls-remote in a container: %v:\n%s", err, out)
	}
	out, err = inBox(d, task, "docker run -q --rm "+nestedImage+" -sS -v -o /dev/null -w 'code %{http_code}\n' 'https://"+gitHost+gitRepo+"/info/refs?service=git-upload-pack' 2>&1")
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

// awsTrusts copies an object with the CRT transfer client on Amazon Linux, whose bundle path is a symlink, and which
// reads neither the bundle nor SSL_CERT_FILE, only AWS_CA_BUNDLE.
func awsTrusts(t *testing.T, d *Docker, task domain.TaskID) {
	copyObject := "aws configure set default.s3.preferred_transfer_client crt && " +
		"aws s3 cp --no-sign-request --no-progress --endpoint-url https://" + s3Host + " s3://acme/zen -"
	out, err := inBox(d, task, "docker run -q --rm -e AWS_DEFAULT_REGION=us-east-1 --entrypoint sh "+awsImage+" -c '"+copyObject+"' 2>&1")
	if err != nil || out != "ok" {
		t.Fatalf("aws s3 cp through the CRT: %v:\n%s", err, out)
	}
}

func failedUpdateRefuses(t *testing.T, d *Docker, task domain.TaskID) {
	line := "mkdir -p /tmp/cabroken && cat > /tmp/cabroken/Dockerfile <<'EOF'\n" +
		"FROM " + pythonImage + "\n" +
		"RUN ln -sf /bin/false /usr/sbin/update-ca-certificates\n" +
		"EOF\n" +
		"docker build -q -t ca-broken /tmp/cabroken >/dev/null && " +
		"docker run -q --rm ca-broken echo started 2>&1; echo \"exit $?\"; docker rmi ca-broken >/dev/null"
	out, err := inBox(d, task, line)
	if err != nil || strings.Contains(out, "started") || !strings.Contains(out, "moor: could not add the proxy CA to ") ||
		!strings.Contains(out, "update-ca-certificates exited 1") || strings.HasSuffix(out, "exit 0") {
		t.Fatalf("a container whose update command fails must not start and docker must print why: %v:\n%s", err, out)
	}
}
