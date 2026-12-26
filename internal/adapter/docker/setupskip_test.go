package docker

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// countedSetup takes a few seconds and adds a line to an ignored file each time it runs, which the state keeps.
const countedSetup = "sleep 3 && echo ran >> .count"

type skipSource struct{ url, host, main, relocked string }

func skipRepo(t *testing.T) skipSource {
	t.Helper()
	dir := t.TempDir()
	host := serveGit(t, filepath.Join(dir, "src"))
	repo := filepath.Join(dir, "shop")
	git := func(args ...string) string {
		return sh(t, "git", append([]string{"-C", repo, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
	}
	commit := func(files map[string]string) string {
		for f, text := range files {
			writeFile(t, filepath.Join(repo, f), text)
		}
		git("add", "-A")
		git("commit", "-qm", "seed")
		return git("rev-parse", "HEAD")
	}
	sh(t, "git", "init", "-q", "-b", "main", repo)
	s := skipSource{url: "http://" + host + "/shop.git", host: host}
	s.main = commit(map[string]string{".gitignore": ".count\n", "package-lock.json": "{\"v\": 1}\n", "app.js": "one\n"})
	git("checkout", "-q", "-b", "relock")
	s.relocked = commit(map[string]string{"package-lock.json": "{\"v\": 2}\n"})
	sh(t, "git", "clone", "-q", "--bare", repo, filepath.Join(dir, "src", "shop.git"))
	return s
}

func TestABoxFromAPreparedStateSkipsSetupOnTheSameDependencyFilesAndRunsItOnAChangedLockfile(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	src := skipRepo(t)
	portal, _ := fakePortal(t, src.host)
	dropWarm(t, d, "skip")
	at := func(commit string) Checkout {
		return Checkout{URL: src.url, Host: src.host, Commit: commit, Dir: "shop"}
	}
	ws, err := d.BuildWarm(context.Background(), WarmBuild{Key: "skip", Task: "wbs", Checkout: at(src.main), Setup: countedSetup, Portal: portal, BoxToken: "box.t"})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	same := startOn(t, d, portal, ws, "ss1", at(src.main))
	if !same.verdict.Skip || same.count != "ran" {
		t.Errorf("on the same commit: %+v, .count %q, want skipped with the state's one run", same.verdict, same.count)
	}
	changed := startOn(t, d, portal, ws, "ss2", at(src.relocked))
	if changed.verdict.Skip || changed.verdict.Why != "package-lock.json differs from the prepared state" || changed.count != "ran\nran" {
		t.Errorf("on a changed lockfile: %+v, .count %q, want setup run once more", changed.verdict, changed.count)
	}
	t.Logf("reading the inputs took %s and %s; setup skipped in %s, ran in %s", same.read, changed.read, same.took, changed.took)
}

type started struct {
	verdict domain.SetupVerdict
	count   string
	read    time.Duration
	took    time.Duration
}

// startOn makes a Box from ws for task, checks c out and sets it up as the runner does on a current state.
func startOn(t *testing.T, d *Docker, portal string, ws domain.WarmState, task domain.TaskID, c Checkout) started {
	t.Helper()
	ctx := context.Background()
	box := upWarm(t, d, portal, task, ws)
	if _, err := d.Checkout(ctx, task, domain.MainBox, c); err != nil {
		t.Fatalf("check out: %v", err)
	}
	begin := time.Now()
	st, err := d.SetupState(ctx, task, domain.MainBox, "shop")
	read := time.Since(begin)
	if err != nil || st.Started || st.Warm != ws.Key {
		t.Fatalf("setup state %+v, %v", st, err)
	}
	out := started{read: read}
	begin = time.Now()
	out.verdict = domain.SetupSkip(true, st.Built, domain.SetupRecord{Line: countedSetup, Files: st.Files, Dir: "shop", Vars: st.Vars})
	run := SetupRun{Task: task, Box: domain.MainBox, Dir: "shop", Line: countedSetup}
	if out.verdict.Skip {
		run.Skip = out.verdict.Why
	}
	if _, err := d.RunSetup(ctx, run, nil); err != nil {
		t.Fatalf("set up: %v", err)
	}
	out.took = time.Since(begin)
	out.count = strings.TrimSpace(inTree(t, box, "cat .count"))
	if again, err := d.SetupState(ctx, task, domain.MainBox, "shop"); err != nil || again.Skipped != out.verdict.Skip || again.Started == out.verdict.Skip {
		t.Errorf("after setup the state is %+v, %v", again, err)
	}
	return out
}
