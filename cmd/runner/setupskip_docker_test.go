package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// skipLine takes a second and adds a line to an ignored file each time it runs, which the prepared state keeps. The file
// shows from outside whether the line ran in a Box.
const skipLine = "sleep 1; echo ran >> .count"

// envLine writes the value of the Box variable SETUPENV, or unset, to the same file each time it runs.
const envLine = "sleep 1; echo \"$(printenv SETUPENV || echo unset)\" >> .count"

// varsDiffer is the row of a start whose Box variables differ from the state's: the names and how each differs.
func varsDiffer(how string) string {
	return "the Box variables differ from the prepared state's (" + how + ")"
}

var (
	envA = []wire.EnvVar{{Name: "SETUPENV", Value: "a"}}
	envB = []wire.EnvVar{{Name: "SETUPENV", Value: "b"}}
)

// skipBranch is a branch of a repository seeded for a test: the files it sets over the first branch's.
type skipBranch struct {
	name  string
	files map[string]string
}

func skipSh(t *testing.T, name string, args ...string) string {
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

func bridgeGateway(t *testing.T) string {
	t.Helper()
	return skipSh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
}

// serveSkipRepos serves the bare repositories below root over HTTP on the Docker bridge's gateway, where a Box's proxy
// reaches them, and gives the address.
func serveSkipRepos(t *testing.T, root string) string {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(bridgeGateway(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: &cgi.Handler{
		Path: filepath.Join(skipSh(t, "git", "--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, InheritEnv: []string{"PATH"},
	}}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// writeSkipFiles writes the files below dir, making their folders. A text "link:<target>" makes a symbolic link.
func writeSkipFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for f, text := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(p)
		var err error
		if target, ok := strings.CutPrefix(text, "link:"); ok {
			err = os.Symlink(target, p)
		} else {
			err = os.WriteFile(p, []byte(text), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// seedSkipRepo makes <root>/<path>.git from branches: the first holds every file, and each later one is the first with its
// files changed. It gives the commit of each branch.
func seedSkipRepo(t *testing.T, root, path string, branches []skipBranch) map[string]string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "work")
	git := func(args ...string) string {
		return skipSh(t, "git", append([]string{"-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed", "-c", "protocol.file.allow=always"}, args...)...)
	}
	skipSh(t, "git", "init", "-q", "-b", "main", work)
	commits := map[string]string{}
	for i, b := range branches {
		if i > 0 {
			git("checkout", "-q", "-b", b.name, "main")
		}
		writeSkipFiles(t, work, b.files)
		git("add", "-A")
		git("commit", "-qm", b.name)
		commits[b.name] = git("rev-parse", "HEAD")
	}
	skipSh(t, "git", "clone", "-q", "--bare", work, filepath.Join(root, path+".git"))
	return commits
}

// rulesPortal serves policies that let a Box reach host, at the Docker bridge's gateway where a task's proxies reach it.
func rulesPortal(t *testing.T, host string) string {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(bridgeGateway(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	box := map[string]any{"version": 1, "rules": []any{map[string]any{"name": "source", "hosts": []string{host}, "allow": []string{"*"}}}}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/internal/policy/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		policy := map[string]any{"version": 1}
		if r.Header.Get("Authorization") == "Bearer box.t" {
			policy = box
		}
		_ = json.NewEncoder(w).Encode(policy)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String()
}

// checkoutHost is the real host, with the reader checkout before a lazy Box left out, as uncloned leaves out every one.
type checkoutHost struct{ uncloned }

func (h checkoutHost) Checkout(ctx context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	if c.Reader != nil {
		return h.uncloned.Checkout(ctx, c)
	}
	return h.host.Checkout(ctx, c)
}

// skipRun is a runner on the real host, whose checkouts come from the repositories served at src.
type skipRun struct {
	t      *testing.T
	g      *rig
	s      *link.Session
	lines  <-chan wire.TaskWatchLine
	prefix string
	portal string
	// probe, when set, is a shell command run in the work tree before the task stops, and its output is skipStart.probe.
	probe string
	n     int
}

func startSkipRun(t *testing.T, src string, within time.Duration) *skipRun {
	t.Helper()
	h, prefix := realHost(t)
	g := rigWithin(t, within)
	cfg := runnerConfig(g.portal.Agent(), checkoutHost{h}, sessions{connect: h.connect, attach: g.ttys.attach, clear: g.clear, argv: []string{"harness"}}, "http://"+src+"/{path}.git")
	cfg.TurnSettle = 20 * time.Millisecond
	cfg.HeldDir = g.heldDir
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("runner ended with %v", err)
		}
	})
	t.Cleanup(func() {
		for _, v := range strings.Fields(skipSh(t, "docker", "volume", "ls", "-q", "--filter", "name="+prefix+"-git")) {
			_ = exec.Command("docker", "volume", "rm", "-f", v).Run()
		}
	})
	return &skipRun{t: t, g: g, s: s, lines: watch(t, g.ctx, s), prefix: prefix, portal: rulesPortal(t, src)}
}

func (r *skipRun) access() wire.ProxyAccess {
	return wire.ProxyAccess{Portal: r.portal, BoxToken: "box.t", DeskToken: "desk.t"}
}

var skipRepoName = wire.Repo{Host: "github.com", Path: "example-org/shop-web"}

// next is a name no earlier task of the run has.
func (r *skipRun) next(prefix string) string {
	r.n++
	return prefix + string(rune('a'+r.n))
}

// prepare builds the prepared state of the commit with the setup line and the settings' Box variables env, as the portal
// asks a runner to, and removes it with the test.
func (r *skipRun) prepare(commit, line string, env []wire.EnvVar) wire.WarmState {
	r.t.Helper()
	b := wire.WarmBuild{Key: "skipproof-" + randSkip(r.t), Task: r.next("warm-skipproof"), Repo: skipRepoName, Commit: commit, Setup: line, Proxies: r.access(), BoxEnv: env}
	var got wire.WarmBuildReply
	if err := call(r.g.ctx, r.s, wire.KindWarmBuild, b, &got); err != nil {
		r.t.Fatalf("build the prepared state: %v", err)
	}
	r.t.Cleanup(func() {
		_ = exec.Command("docker", "rmi", got.State.Image).Run()
		_ = exec.Command("docker", "volume", "rm", got.State.Volume).Run()
	})
	return got.State
}

func randSkip(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// saved is the state a task whose Box has the variables env saves once its setup line ran, as a Prepare task saves one,
// and removes it with the test.
func (r *skipRun) saved(commit, line string, env []wire.EnvVar) wire.WarmState {
	r.t.Helper()
	id := r.next("s")
	msg := startMsg(id, 1, 1)
	msg.Proxies, msg.Repo, msg.Commit, msg.Setup, msg.LazyBox, msg.BoxEnv = r.access(), skipRepoName, commit, line, true, env
	if err := call(r.g.ctx, r.s, wire.KindTaskStart, msg, nil); err != nil {
		r.t.Fatal(err)
	}
	await(r.t, r.g.ctx, r.lines, "the session live", sessionIs(id, "live"))
	spec := specOf(msg)
	spec.Save = true
	if err := call(r.g.ctx, r.s, wire.KindBoxStart, wire.BoxStart{Fence: msg.Fence, Spec: spec}, nil); err != nil {
		r.t.Fatalf("Box start: %v", err)
	}
	await(r.t, r.g.ctx, r.lines, "the setup row", phaseIs(id, domain.PhaseSetup))
	var got wire.WarmSaveReply
	if err := call(r.g.ctx, r.s, wire.KindWarmSave, wire.WarmSave{Fence: msg.Fence, Key: "skipproof-" + randSkip(r.t)}, &got); err != nil {
		r.t.Fatalf("save the state: %v", err)
	}
	r.t.Cleanup(func() {
		_ = exec.Command("docker", "rmi", got.State.Image).Run()
		_ = exec.Command("docker", "volume", "rm", got.State.Volume).Run()
	})
	if err := call(r.g.ctx, r.s, wire.KindTaskStop, wire.TaskStop{Fence: msg.Fence}, nil); err != nil {
		r.t.Fatal(err)
	}
	return got.State
}

// unrecorded is ws's image with the setup record's label empty, as a state built before the record existed has it.
func (r *skipRun) unrecorded(ws wire.WarmState) wire.WarmState {
	r.t.Helper()
	c := skipSh(r.t, "docker", "create", ws.Image)
	tag := "moor-warm:skipproof-" + randSkip(r.t)
	skipSh(r.t, "docker", "commit", "--change", "LABEL moor.warm.setup=", c, tag)
	_ = exec.Command("docker", "rm", "-f", c).Run()
	ws.Image = tag
	r.t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })
	return ws
}

// skipStart is how one task start on a prepared state went: its rows with the seconds each came after the start, the
// ignored file the setup line writes, and the seconds from the start to the live session and from the Box start to its end.
type skipStart struct {
	rows           []string
	setup          string
	count, probe   string
	live, boxReady time.Duration
}

// add keeps the row a line of task id carries, and the row that says what setup did.
func (s *skipStart) add(id string, after time.Duration, l wire.TaskWatchLine) {
	if l.Task != id || l.Part != wire.NotePart {
		return
	}
	s.rows = append(s.rows, after.Round(100*time.Millisecond).String()+"  "+l.Text)
	if p, _ := domain.NotePhase(l.Text); p == domain.PhaseSetup || p == domain.PhaseSetupFailed {
		s.setup = l.Text
	}
}

// startOnState starts a lazy task of commit with line on ws, asks for its Box as the first command does, and reads the rows
// and the counter file. The task is stopped after.
func (r *skipRun) startOnState(ws wire.WarmState, commit, line string, mut ...func(*wire.TaskStart)) skipStart {
	r.t.Helper()
	id := r.next("p")
	msg := startMsg(id, 1, 1)
	msg.Proxies, msg.Repo, msg.Commit, msg.Setup, msg.LazyBox = r.access(), skipRepoName, commit, line, true
	ws.Current = true
	msg.Warm = &ws
	for _, m := range mut {
		m(&msg)
	}
	var out skipStart
	begin := time.Now()
	note := func(l wire.TaskWatchLine) { out.add(id, time.Since(begin), l) }
	if err := call(r.g.ctx, r.s, wire.KindTaskStart, msg, nil); err != nil {
		r.t.Fatal(err)
	}
	await(r.t, r.g.ctx, r.lines, "the session live", func(l wire.TaskWatchLine) bool { note(l); return sessionIs(id, "live")(l) })
	out.live = time.Since(begin)
	boxBegin := time.Now()
	if err := call(r.g.ctx, r.s, wire.KindBoxStart, wire.BoxStart{Fence: msg.Fence, Spec: specOf(msg)}, nil); err != nil {
		r.t.Fatalf("Box start: %v", err)
	}
	out.boxReady = time.Since(boxBegin)
	await(r.t, r.g.ctx, r.lines, "the setup row", func(l wire.TaskWatchLine) bool { note(l); return out.setup != "" })
	out.count = strings.TrimSpace(skipSh(r.t, "docker", "exec", r.prefix+"-"+id+"-box", "sh", "-c", "cat /workspace/.count 2>/dev/null || true"))
	if r.probe != "" {
		out.probe = skipSh(r.t, "docker", "exec", r.prefix+"-"+id+"-box", "sh", "-c", "cd /workspace && "+r.probe)
	}
	if err := call(r.g.ctx, r.s, wire.KindTaskStop, wire.TaskStop{Fence: msg.Fence}, nil); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func TestAStartOnAPreparedStateSkipsSetupOnlyWhenNoInputChangedAndSaysWhy(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "example-org"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := serveSkipRepos(t, root)
	c := seedSkipRepo(t, root, "example-org/shop-web", []skipBranch{
		{"main", map[string]string{
			".gitignore": ".count\n", "package-lock.json": "{\"v\": 1}\n", "app/patches/react+1.patch": "one\n", "src/main.js": "one\n",
			"shared/lock.json": "{\"v\": 1}\n", "web/package-lock.json": "link:../shared/lock.json",
		}},
		{"relock", map[string]string{"package-lock.json": "{\"v\": 2}\n"}},
		{"relink", map[string]string{"shared/lock.json": "{\"v\": 2}\n"}},
		{"repatch", map[string]string{"app/patches/react+1.patch": "two\n"}},
		{"source", map[string]string{"src/main.js": "two\n"}},
	})
	r := startSkipRun(t, src, 15*time.Minute)
	state := r.prepare(c["main"], skipLine, nil)
	built, withA := r.prepare(c["main"], envLine, nil), r.saved(c["main"], envLine, envA)
	for _, k := range []struct {
		name, commit, line string
		ws                 wire.WarmState
		skipped            bool
		why, count         string
		env                []wire.EnvVar
	}{
		{"the same commit", c["main"], skipLine, state, true, domain.SetupSkipped, "ran", nil},
		{"a changed lockfile", c["relock"], skipLine, state, false, "package-lock.json differs from the prepared state", "ran\nran", nil},
		{"a changed patch file alone", c["repatch"], skipLine, state, false, "app/patches/react+1.patch differs from the prepared state", "ran\nran", nil},
		{"a changed source file alone", c["source"], skipLine, state, true, domain.SetupSkipped, "ran", nil},
		{"a changed setup line", c["main"], skipLine + " # b", state, false, "the setup line differs from the one the prepared state ran", "ran\nran", nil},
		{"a state with no record", c["main"], skipLine, r.unrecorded(state), false, "the prepared state has no record of how it was set up", "ran\nran", nil},
		{"a changed file a linked lockfile points at", c["relink"], skipLine, state, false, "web/package-lock.json differs from the prepared state", "ran\nran", nil},
		{"a Box variable on a state built with none", c["main"], envLine, built, false, varsDiffer("added SETUPENV"), "unset\nb", envB},
		{"the same Box variables as the saved state's", c["main"], envLine, withA, true, domain.SetupSkipped, "a", envA},
		{"a changed value with the same names", c["main"], envLine, withA, false, varsDiffer("changed SETUPENV"), "a\nb", envB},
		{"an added name", c["main"], envLine, withA, false, varsDiffer("added OTHER"), "a\na", append(slices.Clone(envA), wire.EnvVar{Name: "OTHER", Value: "1"})},
	} {
		got := r.startOnState(k.ws, k.commit, k.line, func(m *wire.TaskStart) { m.BoxEnv = k.env })
		want, other := "\nsetup skipped: "+k.why, "\nsetup ran: "
		if !k.skipped {
			want, other = "\nsetup ran: "+k.why, "\nsetup skipped: "
		}
		if !strings.Contains(got.setup, want) || strings.Contains(got.setup, other) || got.count != k.count {
			t.Errorf("%s: row %q, .count %q, want the row to hold %q and .count %q", k.name, got.setup, got.count, strings.TrimSpace(want), k.count)
		}
		t.Logf("%s\n  rows: %q\n  .count: %q", k.name, got.rows, got.count)
	}
}

// liveLine writes the Box variable GH_REPO, or unset, to the counter file each time it runs.
const liveLine = "sleep 1; echo \"${GH_REPO:-unset}\" >> .count"

// plantedEmail is a value no record may hold.
const plantedEmail = "planted-7f3a9c@users.example.org"

// liveEnv are the variables every task's Box gets on the live service, named in BOX_ENV, with stand-in values.
var liveEnv = []wire.EnvVar{
	{Name: "GH_TOKEN", Value: "moor-placeholder-github-api"},
	{Name: "GH_REPO", Value: string(skipRepoName.Path)},
	{Name: "GIT_AUTHOR_NAME", Value: "moor bot"},
	{Name: "GIT_AUTHOR_EMAIL", Value: plantedEmail},
	{Name: "GIT_COMMITTER_NAME", Value: "moor bot"},
	{Name: "GIT_COMMITTER_EMAIL", Value: plantedEmail},
}

// liveEnvWith is liveEnv with the variables of set put in, a variable of an empty value left out.
func liveEnvWith(set ...wire.EnvVar) []wire.EnvVar {
	out := slices.Clone(liveEnv)
	for _, v := range set {
		out = slices.DeleteFunc(out, func(o wire.EnvVar) bool { return o.Name == v.Name })
		if v.Value != "" {
			out = append(out, v)
		}
	}
	return out
}

func TestAStateTheWarmBuildMadeIsSkippedByATaskWithTheSameBoxVariablesAndRunWhenOneDiffers(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "example-org"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := serveSkipRepos(t, root)
	c := seedSkipRepo(t, root, "example-org/shop-web", []skipBranch{{"main", map[string]string{".gitignore": ".count\n", "package-lock.json": "{\"v\": 1}\n"}}})
	r := startSkipRun(t, src, 10*time.Minute)
	ws := r.prepare(c["main"], liveLine, liveEnv)
	label := skipSh(t, "docker", "image", "inspect", "-f", "{{index .Config.Labels \"moor.warm.setup\"}}", ws.Image)
	if !strings.Contains(label, "GIT_AUTHOR_EMAIL") || strings.Contains(label, plantedEmail) || strings.Contains(label, "moor bot") {
		t.Errorf("the state's record %q, want the variables' names and none of their values", label)
	}
	repo := string(skipRepoName.Path)
	for _, k := range []struct {
		name, why, count string
		skipped          bool
		env              []wire.EnvVar
	}{
		{"the same variables", domain.SetupSkipped, repo, true, liveEnv},
		{"one more variable", varsDiffer("added NPM_TOKEN"), repo + "\n" + repo, false, liveEnvWith(wire.EnvVar{Name: "NPM_TOKEN", Value: "moor-placeholder-npm"})},
		{"a variable fewer", varsDiffer("removed GH_TOKEN"), repo + "\n" + repo, false, liveEnvWith(wire.EnvVar{Name: "GH_TOKEN"})},
		{"another value", varsDiffer("changed GIT_AUTHOR_EMAIL"), repo + "\n" + repo, false, liveEnvWith(wire.EnvVar{Name: "GIT_AUTHOR_EMAIL", Value: "other@users.example.org"})},
	} {
		got := r.startOnState(ws, c["main"], liveLine, func(m *wire.TaskStart) { m.BoxEnv = k.env })
		want := "\nsetup ran: " + k.why
		if k.skipped {
			want = "\nsetup skipped: " + k.why
		}
		if !strings.Contains(got.setup, want) || got.count != k.count || strings.Contains(got.setup, plantedEmail) {
			t.Errorf("%s: row %q, .count %q, want the row to hold %q and .count %q", k.name, got.setup, got.count, strings.TrimSpace(want), k.count)
		}
		t.Logf("%s\n  rows: %q\n  .count: %q", k.name, got.rows, got.count)
	}
}
