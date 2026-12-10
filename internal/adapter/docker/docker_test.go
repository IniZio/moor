package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
	"github.com/IniZio/moor/internal/domain"
)

const dockerEnv = "MOOR_TEST_DOCKER"

// testImages are the images make images built, under the tag make passes in MOOR_IMAGE_TAG.
var testImages = Images{Box: image("box"), Desk: image("desk"), Relay: image("relay"), Proxy: image("proxy")}

func image(name string) string {
	tag := os.Getenv("MOOR_IMAGE_TAG")
	if tag == "" {
		tag = "dev"
	}
	return "moor-fresh-" + name + ":" + tag
}

// boxAllow is a public package registry plus the Docker Hub hosts a nested pull needs.
var boxAllow = []string{
	"registry.npmjs.org", "registry-1.docker.io", "auth.docker.io",
	"production.cloudflare.docker.com", "production.cloudfront.docker.com",
	"docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com",
	"docker-images-prod.s3.dualstack.us-east-1.amazonaws.com",
}

const firstRead = 5 * time.Second

const nestedImage = "curlimages/curl:8.17.0@sha256:935d9100e9ba842cdb060de42472c7ca90cfe9a7c96e4dacb55e79e560b3ff40"

// blockedHosts are the host:port of each request the proxies reported as blocked.
type blockedHosts struct {
	mu    sync.Mutex
	hosts []string
}

func (b *blockedHosts) has(hostPort string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Contains(b.hosts, hostPort)
}

// fakePortal serves the proxies their policy from the host, at the Docker bridge's gateway, which a task's
// egress network reaches. The Box egress proxy gets boxAllow and the desk proxy one registry. Each proxy's first
// read waits firstRead, as a portal behind a slow name lookup does. boxHosts are more hosts the Box egress proxy allows.
func fakePortal(t *testing.T, boxHosts ...string) (string, *blockedHosts) {
	t.Helper()
	return portalWith(t, map[string]any{"version": 1, "rules": registry(append(boxHosts, boxAllow...)...)})
}

func registry(hosts ...string) []any {
	return []any{map[string]any{"name": "registry", "hosts": hosts, "allow": []string{"*"}}}
}

func portalWith(t *testing.T, box any) (string, *blockedHosts) {
	t.Helper()
	gw := sh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatal(err)
	}
	policies := map[string]any{
		"Bearer box.t":  box,
		"Bearer desk.t": map[string]any{"version": 1, "rules": registry("registry.npmjs.org")},
	}
	blocked := &blockedHosts{}
	var seen sync.Map
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := policies[r.Header.Get("Authorization")]
		switch {
		case !ok:
			http.Error(w, "no", http.StatusUnauthorized)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/policy/"):
			if _, again := seen.LoadOrStore(r.Header.Get("Authorization"), true); !again {
				time.Sleep(firstRead)
			}
			_ = json.NewEncoder(w).Encode(p)
		case r.URL.Path == "/internal/blocked":
			var in struct {
				Host string
				Port int
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			blocked.mu.Lock()
			blocked.hosts = append(blocked.hosts, net.JoinHostPort(in.Host, strconv.Itoa(in.Port)))
			blocked.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String(), blocked
}

// adapter gives the test its own prefix and fails it if anything with that prefix is left after it.
// This is the only skip in the package: without Docker and the images there is nothing to run.
func adapter(t *testing.T) Config {
	t.Helper()
	if os.Getenv(dockerEnv) != "1" {
		t.Skipf("%s is not 1: these tests start real containers, run them with make test-docker", dockerEnv)
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Prefix: "moorft-" + hex.EncodeToString(b), Images: testImages, Labels: dockertest.Labels()}
	t.Cleanup(func() { assertNothingLeft(t, cfg.Prefix) })
	return cfg
}

func assertNothingLeft(t *testing.T, prefix string) {
	t.Helper()
	for _, kind := range []string{"container", "network", "volume"} {
		args := []string{kind, "ls", "-q", "--filter", "name=" + prefix}
		if kind == "container" {
			args = []string{"ps", "-a", "-q", "--filter", "name=" + prefix}
		}
		left := strings.Fields(sh(t, "docker", args...))
		if len(left) > 0 {
			t.Errorf("%d %s(s) named %s* left behind: %v", len(left), kind, prefix, left)
			rm := map[string][]string{"container": {"rm", "-f"}, "network": {"network", "rm"}, "volume": {"volume", "rm", "-f"}}[kind]
			_, _ = exec.Command("docker", append(rm, left...)...).CombinedOutput()
		}
	}
}

// sh runs a command; a docker command that makes an object marks it as this test process's.
func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	if name == "docker" {
		args = dockertest.Owned(args)
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// inBox runs a command the way the desk's harness does: bash -c in the desk, carried into the Box.
func inBox(d *Docker, task domain.TaskID, script string) (string, error) {
	out, err := exec.Command("docker", "exec", "-e", "BOX_SSH=rootless@"+d.name(task, string(Box)),
		d.name(task, string(Desk)), "bash", "-c", script).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func ids(t *testing.T, d *Docker) map[Part]string {
	t.Helper()
	tasks, err := d.List(context.Background())
	if err != nil || len(tasks) != 1 {
		t.Fatalf("list: %v, %d tasks", err, len(tasks))
	}
	got := map[Part]string{}
	for _, c := range tasks[0].Containers {
		if !c.Running {
			t.Errorf("%s is %s", c.Name, c.State)
		}
		got[c.Part] = sh(t, "docker", "inspect", "-f", "{{.Id}}", c.Name)
	}
	return got
}

func waitFile(t *testing.T, container, path string) string {
	t.Helper()
	for range 240 {
		out, err := exec.Command("docker", "exec", container, "cat", path).CombinedOutput()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("%s never appeared in %s", path, container)
	return ""
}

func TestTaskLifecycle(t *testing.T) {
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "t1", Run: 1, Gen: 1}
	portal, blocked := fakePortal(t)
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", TaskToken: "task.t", EtcHosts: specHosts, BoxEnv: specEnv}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })

	var told []string
	spec.Note = func(phase, detail string) { told = append(told, domain.NoteText(phase, detail)) }
	start := time.Now()
	if err := d.Up(ctx, spec); err != nil {
		t.Fatalf("up: %v", err)
	}
	if want := []string{domain.PhaseStarted, domain.PhaseBox, domain.PhaseDesk}; !slices.Equal(told, want) {
		t.Errorf("up told %q, want %q: a pull only when an image was missing, the containers started, then the Box and the desk ready", told, want)
	}
	t.Logf("up to ready in %s", time.Since(start).Round(100*time.Millisecond))
	first := ids(t, d)
	if len(first) != len(parts) {
		t.Fatalf("want %d parts running, got %v", len(parts), first)
	}

	t.Run("the proxies judge by the policy as soon as up returns", func(t *testing.T) { judgedOnceUp(t, d, key.Task) })
	t.Run("only the desk proxy holds the task token", func(t *testing.T) { onlyTheDeskProxyHoldsTheTaskToken(t, d, key.Task) })
	t.Run("box cannot reach the desk proxy", func(t *testing.T) { boxCannotReachDeskProxy(t, d, key.Task) })
	t.Run("stand-in runs three commands in the box", func(t *testing.T) { standIn(t, d, key.Task) })
	t.Run("nested container fetches and writes a bind mount", func(t *testing.T) { nested(t, d, key.Task) })
	t.Run("a nested container with no proxy settings is refused an unlisted host", func(t *testing.T) { nestedRefused(t, d, key.Task, blocked) })
	t.Run("a tool go install writes is on the PATH of a Box shell", func(t *testing.T) { goInstalledToolOnPath(t, d, key.Task) })
	t.Run("a screenshot the Box takes opens on the desk at the same path", func(t *testing.T) { screenshotOnDesk(t, d, key.Task) })
	t.Run("the Box runs perl and its browser has a colour emoji font", func(t *testing.T) { boxHasPerlAndEmojiFont(t, d, key.Task) })
	var checkedOut string
	t.Run("the checkout runs once and keeps work in progress", func(t *testing.T) { checkedOut = checkoutOnce(t, d, key.Task) })
	setupLines(t, d, key.Task)
	t.Run("a stopped Box keeps its files and starts again", func(t *testing.T) { stopStart(t, d, key) })
	t.Run("up twice changes nothing", func(t *testing.T) {
		if err := d.Up(ctx, spec); err != nil {
			t.Fatal(err)
		}
		if again := ids(t, d); !equal(first, again) {
			t.Fatalf("containers changed: %v then %v", first, again)
		}
	})
	t.Run("recreate replaces only the box", func(t *testing.T) { recreate(t, d, spec, first) })
	t.Run("a recreated Box keeps the work tree and checks out nothing", func(t *testing.T) { checkoutKept(t, d, key.Task, checkedOut) })
	t.Run("another adapter lists the task and takes it down", func(t *testing.T) { readopt(t, cfg, Key{Task: key.Task, Run: 1, Gen: 2}) })
}

func setupLines(t *testing.T, d *Docker, task domain.TaskID) {
	t.Run("the setup line runs once and keeps the tail of its output", func(t *testing.T) { setupRuns(t, d, task) })
	t.Run("a setup line that failed is not run again in the Box", func(t *testing.T) { setupFailsOnce(t, d, task) })
	t.Run("a setup line gets the environment of an agent session", func(t *testing.T) { setupSessionEnv(t, d, task) })
	t.Run("a setup line still running is joined, told as it runs, and never started twice", func(t *testing.T) { setupJoined(t, d, task) })
}

func judgedOnceUp(t *testing.T, d *Docker, task domain.TaskID) {
	for _, p := range []Part{Box, Desk} {
		out, _ := exec.Command("docker", "exec", d.name(task, string(p)), "sh", "-c",
			"curl -sS -w '%{http_code}' --proxy \"$HTTPS_PROXY\" https://unlisted.example/").CombinedOutput()
		if want := hostRefused("unlisted.example") + "403"; string(out) != want {
			t.Errorf("%s: curl of an unlisted host printed:\n%s\nwant the four lines and the policy's 403:\n%s", p, out, want)
		}
	}
}

// hostRefused is the four lines a request for / on host prints, under a policy that names no saved spec.
func hostRefused(host string) string {
	return "moor refused GET https://" + host + "/\n" +
		"host " + host + ": no task, repository or org rule allows GET / on it\n" +
		"Narrowest line: task spec permissions.hosts: [" + host + "]\n" +
		"Propose that line as a change to this task's spec with the propose tool: call it with no arguments to read the spec, " +
		"then again with why, target task_spec and the whole spec with that line as text. List every refusal in this task: the refused tool\n"
}

// onlyTheDeskProxyHoldsTheTaskToken checks the desk holds the placeholder its publish tool presents, and the
// desk proxy, which swaps it on the wire, holds the token.
func onlyTheDeskProxyHoldsTheTaskToken(t *testing.T, d *Docker, task domain.TaskID) {
	for _, p := range parts {
		env := sh(t, "docker", "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", d.name(task, string(p)))
		if has := strings.Contains(env, "task.t"); has != (p == DeskProxy) {
			t.Errorf("%s holds the task token: %v", p, has)
		}
		if p == Desk && (!strings.Contains(env, "MOOR_TASK=t1\n") || !strings.Contains(env, "MOOR_TASK_TOKEN="+taskPlaceholder+"\n")) {
			t.Errorf("the desk does not know its task or lacks the placeholder:\n%s", env)
		}
	}
}

func equal(a, b map[Part]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func boxCannotReachDeskProxy(t *testing.T, d *Docker, task domain.TaskID) {
	ipsOut := sh(t, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", d.name(task, string(DeskProxy)))
	ips := strings.Fields(ipsOut)
	if len(ips) != 2 {
		t.Fatalf("desk proxy addresses: %q", ipsOut)
	}
	if out, err := exec.Command("docker", "exec", d.name(task, string(Desk)), "bash.real", "-c",
		"exec 3<>/dev/tcp/"+d.name(task, string(DeskProxy))+"/8080").CombinedOutput(); err != nil {
		t.Fatalf("the desk cannot reach its own proxy, so this check proves nothing: %v: %s", err, out)
	}
	for _, target := range append(ips, d.name(task, string(DeskProxy))) {
		out, err := exec.Command("docker", "exec", d.name(task, string(Box)),
			"curl", "-sS", "-m", "3", "--noproxy", "*", "http://"+target+":8080/").CombinedOutput()
		if err == nil {
			t.Errorf("box reached the desk proxy at %s: %s", target, out)
		}
	}
}

func standIn(t *testing.T, d *Docker, task domain.TaskID) {
	desk := d.name(task, string(Desk))
	sh(t, "docker", "exec", desk, "hc", "run", "--bg", "--name", "task", "--no-parent", "--cwd", "/workspace", "harness")
	sh(t, "docker", "exec", desk, "touch", "/desk/go")
	got := waitFile(t, desk, "/desk/standin.out")
	lines := strings.Split(got, "\n")
	ok := len(lines) == 3 && lines[0] == "write rc=0 0" && lines[1] == "allowed rc=0 200" &&
		strings.HasPrefix(lines[2], "blocked rc=") && !strings.HasPrefix(lines[2], "blocked rc=0 ") && strings.HasSuffix(lines[2], " 403")
	if !ok {
		t.Fatalf("stand-in wrote %q, want write as uid 0 in the namespace, 200 from the allowed host, a failed fetch with 403 from the blocked one", lines)
	}
	if owner := sh(t, "docker", "exec", d.name(task, string(Box)), "stat", "-c", "%u", "/workspace/standin.txt"); owner != BoxUID {
		t.Fatalf("the file the stand-in wrote is owned by %s outside the namespace, want the Box user %s", owner, BoxUID)
	}
	everyShellInTheBox(t, d, task)
}

// everyShellInTheBox reads what the stand-in ran in each way a harness spawns its shell: each one ran in the Box, in
// the folder it was started in, with its arguments, and wrote where the desk reads its temp files.
func everyShellInTheBox(t *testing.T, d *Docker, task domain.TaskID) {
	box := d.name(task, string(Box))
	want := []string{
		"plain rc=0 " + box, "login rc=0 " + box, "cluster rc=0 " + box, "errexit rc=0 " + box,
		"args rc=0 name one " + box, "shell rc=0 " + box, "cwd rc=0 /workspace/sub " + box, "tmp rc=0 " + box,
	}
	if got := strings.Split(waitFile(t, d.name(task, string(Desk)), "/desk/shells.out"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("the shells ran as\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// nestedRefused checks a nested container holds no proxy settings, and that the redirect takes its connection to
// an unlisted host to the egress proxy, which refuses it and reports it.
func nestedRefused(t *testing.T, d *Docker, task domain.TaskID, blocked *blockedHosts) {
	if env, err := inBox(d, task, "docker run --rm --entrypoint env "+nestedImage); err != nil || strings.Contains(strings.ToLower(env), "proxy=") {
		t.Fatalf("a nested container's environment: %v:\n%s", err, env)
	}
	if out, err := inBox(d, task, "docker run --rm "+nestedImage+" -sS -m 10 -w '%{http_code}' https://example.com/"); err != nil || out != hostRefused("example.com")+"403" {
		t.Fatalf("a nested container's curl of a host the policy does not allow printed (%v):\n%s\nwant the four lines and 403", err, out)
	}
	for range 40 {
		if blocked.has("example.com:443") {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("the egress proxy never reported the nested container's refused connection")
}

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

// specHosts are the names a spec gives the Box: one for the Box itself and one for another machine.
var specHosts = []domain.EtcHost{{Name: "api.spec.test", Addr: domain.BoxAddr}, {Name: "db.spec.test", Addr: "10.9.8.7"}}

// specHostsInBox checks the Box resolves the names of specHosts as its start wrote them, serves on its loopback under
// the Box's name, and fetches that service from a nested container given the name through host-gateway.
func specHostsInBox(t *testing.T, d *Docker, task domain.TaskID) {
	line := "getent hosts db.spec.test | grep -q '^10.9.8.7 ' && getent hosts api.spec.test | grep -q '^127.0.0.1 ' && " +
		"mkdir -p /tmp/spec && echo spec-served > /tmp/spec/index.html && " +
		"(setsid nohup python3 -m http.server 8766 --bind 127.0.0.1 -d /tmp/spec >/dev/null 2>&1 </dev/null &) && sleep 1 && " +
		"curl -sS --noproxy '*' http://api.spec.test:8766/ && " +
		"docker run --rm --add-host=api.spec.test:host-gateway " + nestedImage + " -sS -m 10 http://api.spec.test:8766/; " +
		"pkill -f 'http.server 8766'"
	if out, err := inBox(d, task, line); err != nil || strings.Count(out, "spec-served") != 2 {
		t.Fatalf("the spec's hosts in the Box: %v: %s", err, out)
	}
}

// rootInBox writes a name into /etc/hosts as the agent, serves on the Box's loopback under it, and fetches that
// service from a nested container through host-gateway, as a compose file's extra_hosts does, then checks ownUID.
func rootInBox(t *testing.T, d *Docker, task domain.TaskID) {
	line := "grep -q api.box.test /etc/hosts || echo '127.0.0.1 api.box.test' >> /etc/hosts; " +
		"mkdir -p /tmp/served && echo served > /tmp/served/index.html && " +
		"(setsid nohup python3 -m http.server 8765 --bind 127.0.0.1 -d /tmp/served >/dev/null 2>&1 </dev/null &) && " +
		"for i in $(seq 1 50); do curl -sf --noproxy '*' -o /dev/null http://api.box.test:8765/ && break; sleep 0.2; done; " +
		"curl -sS --noproxy '*' http://api.box.test:8765/ && " +
		"docker run --rm --add-host=host.docker.internal:host-gateway " + nestedImage + " -sS -m 10 http://host.docker.internal:8765/; " +
		"pkill -f 'http.server 8765'"
	if out, err := inBox(d, task, line); err != nil || strings.Count(out, "served") != 2 {
		t.Fatalf("hosts and a nested reach to the Box: %v: %s", err, out)
	}
	ownUID(t, d, task)
}

// goInstalledToolOnPath checks that go install's directory is on the PATH of a Box shell, so a tool that make setup
// installs runs at once, with no mise reshim. mise sends go install to GOBIN when the environment sets it. The Box
// has no Go until a task asks mise for one, so a script stands in for the installed binary.
func goInstalledToolOnPath(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, `test "$GOBIN" = /opt/mise/gobin && mkdir -p "$GOBIN" && printf '#!/bin/sh\necho installed\n' > "$GOBIN/moor-gobin-probe" \
		&& chmod +x "$GOBIN/moor-gobin-probe" && moor-gobin-probe; rc=$?; rm -f "$GOBIN/moor-gobin-probe"; exit $rc`)
	if err != nil || out != "installed" {
		t.Fatalf("a binary in GOBIN did not run by name in a Box shell: %v: %q", err, out)
	}
}

// boxHasPerlAndEmojiFont checks two things repositories need that the base distribution leaves out: perl, which some
// setup scripts run, and a colour emoji font, without which the browser draws emoji as empty boxes.
func boxHasPerlAndEmojiFont(t *testing.T, d *Docker, task domain.TaskID) {
	if out, err := inBox(d, task, "perl -e 'print 6*7'"); err != nil || out != "42" {
		t.Fatalf("perl in the Box: %v: %q, want 42", err, out)
	}
	if out, err := inBox(d, task, "fc-list :lang=und-zsye family"); err != nil || !strings.Contains(out, "Emoji") {
		t.Fatalf("fontconfig lists no emoji font in the Box: %v: %q", err, out)
	}
	if out, err := inBox(d, task, "fc-match emoji family"); err != nil || !strings.Contains(out, "Emoji") {
		t.Fatalf("the Box's default emoji font: %v: %q", err, out)
	}
}

// screenshotOnDesk takes a pathless screenshot in the Box, as an agent does, and reads it where its file tools run.
func screenshotOnDesk(t *testing.T, d *Docker, task domain.TaskID) {
	out, err := inBox(d, task, "agent-browser open 'data:text/html,<h1>shot</h1>' >/dev/null && agent-browser screenshot; rc=$?; agent-browser close >/dev/null; exit $rc")
	if err != nil {
		t.Fatalf("screenshot in the Box: %v: %s", err, out)
	}
	path := ""
	for f := range strings.FieldsSeq(out) {
		if strings.HasPrefix(f, "/") && strings.HasSuffix(f, ".png") {
			path = f
		}
	}
	if !strings.HasPrefix(path, "/share/") {
		t.Fatalf("the screenshot went to %q, outside the volume the desk reads: %s", path, out)
	}
	if head := sh(t, "docker", "exec", d.name(task, string(Desk)), "head", "-c", "4", path); head != "\x89PNG" {
		t.Fatalf("the desk read %q from %s, want a PNG", head, path)
	}
}

func recreate(t *testing.T, d *Docker, spec Spec, before map[Part]string) {
	ctx := context.Background()
	desk := d.name(spec.Key.Task, string(Desk))
	sh(t, "docker", "exec", desk, "sh", "-c", "echo kept > /desk/marker")
	next := spec
	next.Key.Gen++
	if err := d.Recreate(ctx, next); err != nil {
		t.Fatalf("recreate: %v", err)
	}
	after := ids(t, d)
	for _, p := range parts {
		if changed := after[p] != before[p]; changed != (p == Box) {
			t.Errorf("%s: replaced %v, want replaced only for the box", p, changed)
		}
	}
	if got := sh(t, "docker", "exec", desk, "cat", "/desk/marker"); got != "kept" {
		t.Fatalf("desk volume after recreate: %q", got)
	}
	if err := d.Up(ctx, spec); !errors.Is(err, ErrStale) {
		t.Fatalf("up with the older key: %v, want ErrStale", err)
	}
}

func readopt(t *testing.T, cfg Config, key Key) {
	ctx := context.Background()
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := d.List(ctx)
	if err != nil || len(tasks) != 1 || tasks[0].Key != key || len(tasks[0].Containers) != len(parts) {
		t.Fatalf("list after restart: %v, %+v, want one task with key %+v and %d containers", err, tasks, key, len(parts))
	}
	if err := d.Down(ctx, key); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := d.Down(ctx, key); err != nil {
		t.Fatalf("second down: %v", err)
	}
	if tasks, err := d.List(ctx); err != nil || len(tasks) != 0 {
		t.Fatalf("list after down: %v, %+v", err, tasks)
	}
	assertNothingLeft(t, cfg.Prefix)
}
