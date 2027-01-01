package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	dockerEnv  = "MOOR_TEST_DOCKER"
	userHeader = "X-E2E-User"
	secretKey  = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
)

// dockerTest skips a test that starts real containers unless make test-docker asked for them. It runs the test beside
// the others: each makes its own schema, prefix, directory and addresses, so tests share the Docker host and nothing else.
func dockerTest(t *testing.T) {
	t.Helper()
	if os.Getenv(dockerEnv) != "1" {
		t.Skipf("%s is not 1: this test starts real containers, run it with make test-docker", dockerEnv)
	}
	t.Parallel()
}

func randHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// build compiles a command of this module, once for the whole run: the tests start the same binary and none changes it.
func build(t *testing.T, pkg string) string {
	t.Helper()
	return compiled(t, "../"+pkg, nil)
}

// builds holds each binary the run compiled, by its source and environment, in a folder the run removes at its end.
var builds = struct {
	sync.Mutex
	dir string
	by  map[string]*compile
}{by: map[string]*compile{}}

type compile struct {
	once sync.Once
	path string
	err  error
}

// compiled gives the path of src built with env added, building it on the first call and making the rest wait for that
// build. A test that needs a build of its own makes it with go build itself.
func compiled(t *testing.T, src string, env []string) string {
	t.Helper()
	key := src + " " + strings.Join(env, " ")
	builds.Lock()
	if builds.dir == "" {
		dir, err := os.MkdirTemp("", "moor-e2e-bin-")
		if err != nil {
			builds.Unlock()
			t.Fatal(err)
		}
		builds.dir = dir
	}
	c, ok := builds.by[key]
	if !ok {
		c = &compile{path: filepath.Join(builds.dir, fmt.Sprintf("%02d-%s", len(builds.by), filepath.Base(src)))}
		builds.by[key] = c
	}
	builds.Unlock()
	c.once.Do(func() {
		cmd := exec.Command("go", "build", "-o", c.path, src)
		cmd.Env = append(os.Environ(), env...)
		if b, err := cmd.CombinedOutput(); err != nil {
			c.err = fmt.Errorf("%w: %s", err, b)
		}
	})
	if c.err != nil {
		t.Fatalf("build %s: %v", src, c.err)
	}
	return c.path
}

// removeBuilds deletes the run's binaries once its tests are over.
func removeBuilds() {
	builds.Lock()
	defer builds.Unlock()
	if builds.dir != "" {
		_ = os.RemoveAll(builds.dir)
	}
}

// proc is a started process whose output goes to a file the test prints when it fails.
type proc struct {
	cmd       *exec.Cmd
	log, name string
}

func start(t *testing.T, name string, env []string, bin string, args ...string) *proc {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), name+".log")
	f, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, args...)
	cmd.Env, cmd.Stdout, cmd.Stderr = append(os.Environ(), env...), f, f
	dockertest.DieWithParent(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &proc{cmd: cmd, log: logPath, name: name}
	track(t, func(k *tracked) { k.procs = append(k.procs, p) })
	t.Cleanup(func() {
		p.stop(t)
		_ = f.Close()
		if t.Failed() {
			keepLog(t, name, logPath)
		}
	})
	return p
}

// shotsDir is the folder a failing test keeps what it saw in: MOOR_E2E_SHOTS when set, else a temp folder.
func shotsDir(t *testing.T) string {
	t.Helper()
	if d := os.Getenv("MOOR_E2E_SHOTS"); d != "" {
		_ = os.MkdirAll(d, 0o755)
		return d
	}
	return t.TempDir()
}

// keepLog copies a process's whole log into the shots folder, so a CI run can upload it, and says where it is.
func keepLog(t *testing.T, name, logPath string) {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Logf("%s log unreadable: %v", name, err)
		return
	}
	dst := filepath.Join(shotsDir(t), strings.ReplaceAll(t.Name(), "/", "_")+"-"+name+".log")
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Logf("%s log not kept: %v", name, err)
		return
	}
	t.Logf("%s log (%d bytes): %s", name, len(b), dst)
}

// stop sends SIGTERM and waits for the process, as a deploy stops a pod.
func (p *proc) stop(t *testing.T) {
	t.Helper()
	if p.cmd.ProcessState != nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = p.cmd.Process.Kill()
		<-done
		t.Errorf("%s did not stop within 30s of SIGTERM", p.cmd.Path)
	}
}

func tail(s string, n int) string {
	lines := strings.Split(s, "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// portal is a portal process on a fixed address, so a restart keeps the address runners dial.
type portal struct {
	bin, addr, dsn string
	env            []string
	p              *proc
}

func (pt *portal) start(t *testing.T) {
	t.Helper()
	env := []string{
		"PORTAL_LISTEN=" + pt.addr, "PORTAL_DATABASE_URL=" + pt.dsn, "PORTAL_USER_HEADER=" + userHeader,
		"PORTAL_SECRET_KEY=" + secretKey, "PORTAL_PUBLIC_URL=http://" + pt.addr,
		"PORTAL_CPU_FLOOR=0", "PORTAL_SWAP_FLOOR=0",
		// The default settles a runner link every 2 s, which a test waits on at each step of a task.
		"PORTAL_LINK_TICK=200ms",
	}
	env = append(env, pt.env...)
	track(t, func(k *tracked) {
		if !slices.Contains(k.portals, pt) {
			k.portals = append(k.portals, pt)
		}
	})
	pt.p = start(t, "portal", env, pt.bin)
	eventually(t, time.Minute, "the portal answers", func() bool {
		b, _ := os.ReadFile(pt.p.log)
		if !strings.Contains(string(b), " listening on "+pt.addr+"\n") {
			return false
		}
		resp, err := http.Get("http://" + pt.addr + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err == nil && resp.StatusCode == http.StatusOK
	})
}

// call sends a request as the signed-in person Mia and decodes a JSON answer into out.
func (pt *portal) call(t *testing.T, method, path string, body any, out any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://"+pt.addr+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(userHeader, "Mia")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: %s: %s", method, path, resp.Status, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, b)
		}
	}
}

// saveSettings saves doc as version 1 the way a person does, setting each of secrets, a value by its key, in the
// Secrets list first.
func (pt *portal) saveSettings(t *testing.T, doc string, secrets ...map[string]string) {
	t.Helper()
	for _, set := range secrets {
		for key, value := range set {
			pt.call(t, http.MethodPut, "/api/settings/secrets/"+key, map[string]string{"value": value}, nil)
		}
	}
	pt.call(t, http.MethodPut, "/api/settings", map[string]any{"base": 0, "text": doc}, nil)
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	if !waitFor(limit, ok) {
		t.Fatalf("timed out after %s waiting for %s", limit, what)
	}
}

// waitFor polls ok until it holds or limit passes, and says whether it held.
func waitFor(limit time.Duration, ok func() bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	// Ask again soon at first, and less often as the wait goes on: most conditions hold within a second.
	for pause := 10 * time.Millisecond; !ok(); pause = min(pause*2, 250*time.Millisecond) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(pause):
		}
	}
	return true
}

func docker(t *testing.T, args ...string) []string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v: %s", args, err, out)
	}
	f := strings.Fields(string(out))
	slices.Sort(f)
	return f
}

func running(t *testing.T, prefix string) []string {
	t.Helper()
	return docker(t, "ps", "-q", "--no-trunc", "--filter", "label=moor.product="+prefix)
}

var kinds = []string{"container", "network", "volume"}

// remaining lists what the runner of prefix has on the host, by kind.
func remaining(t *testing.T, prefix string) map[string][]string {
	t.Helper()
	ls := map[string][]string{
		"container": {"ps", "-a", "-q", "--filter", "name=" + prefix},
		"network":   {"network", "ls", "-q", "--filter", "name=" + prefix},
		"volume":    {"volume", "ls", "-q", "--filter", "name=" + prefix},
	}
	mirrors := mirrorVolumes(t, prefix)
	left := map[string][]string{}
	for _, kind := range kinds {
		ids := docker(t, ls[kind]...)
		if kind == "volume" {
			ids = slices.DeleteFunc(ids, func(v string) bool { return slices.Contains(mirrors, v) })
		}
		if len(ids) > 0 {
			left[kind] = ids
		}
	}
	return left
}

// mirrorVolumes are the git mirrors of prefix, which outlive every task by design.
func mirrorVolumes(t *testing.T, prefix string) []string {
	t.Helper()
	return docker(t, "volume", "ls", "-q", "--filter", "name="+prefix, "--filter", "label="+domain.GitCacheLabel)
}

// leftBehind is what remains of prefix, removed so a failed run leaves nothing either. The git mirrors go too, unreported.
func leftBehind(t *testing.T, prefix string) map[string][]string {
	t.Helper()
	if mirrors := mirrorVolumes(t, prefix); len(mirrors) > 0 {
		_, _ = exec.Command("docker", append([]string{"volume", "rm", "-f"}, mirrors...)...).CombinedOutput()
	}
	left := remaining(t, prefix)
	rm := map[string][]string{"container": {"rm", "-f"}, "network": {"network", "rm"}, "volume": {"volume", "rm", "-f"}}
	for _, kind := range kinds {
		if ids := left[kind]; len(ids) > 0 {
			_, _ = exec.Command("docker", append(rm[kind], ids...)...).CombinedOutput()
		}
	}
	return left
}

// runCmd runs a command; a docker command that makes an object marks it as this test process's.
func runCmd(name string, args ...string) (string, error) {
	return runCmdContext(context.Background(), name, args...)
}

func runCmdContext(ctx context.Context, name string, args ...string) (string, error) {
	if name == "docker" {
		args = dockertest.Owned(args)
	}
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w", name, err)
	}
	return string(out), nil
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(fmt.Errorf("e2e: %w", err))
	}
}
