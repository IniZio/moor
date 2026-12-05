package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var shopRepo = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}

func inputs() domain.WarmInputs {
	return domain.WarmInputs{
		Repo:    shopRepo,
		Files:   []domain.DepFile{{Path: "package-lock.json", Blob: "b1"}, {Path: "Makefile", Blob: "b2"}},
		Patches: []domain.Patch{{Name: "a.patch", Diff: "diff a"}, {Name: "b.patch", Diff: "diff b"}},
		Setup:   "make setup",
		Box:     "sha256:1",
	}
}

func TestTheWarmKeyChangesWithEachInputAndNotWithTheirOrder(t *testing.T) {
	base := inputs().Key()
	reordered := inputs()
	reordered.Files[0], reordered.Files[1] = reordered.Files[1], reordered.Files[0]
	reordered.Patches[0], reordered.Patches[1] = reordered.Patches[1], reordered.Patches[0]
	if reordered.Key() != base {
		t.Error("the order of the files or patches changed the key")
	}
	for name, change := range map[string]func(*domain.WarmInputs){
		"a dependency file's blob":  func(in *domain.WarmInputs) { in.Files[0].Blob = "b9" },
		"a new dependency file":     func(in *domain.WarmInputs) { in.Files = append(in.Files, domain.DepFile{Path: "go.sum", Blob: "b3"}) },
		"a patch's text":            func(in *domain.WarmInputs) { in.Patches[1].Diff = "diff c" },
		"the setup line":            func(in *domain.WarmInputs) { in.Setup = "make setup-ci" },
		"the Box image content":     func(in *domain.WarmInputs) { in.Box = "sha256:2" },
		"the repository":            func(in *domain.WarmInputs) { in.Repo.Path = "example-org/api" },
		"the work tree's directory": func(in *domain.WarmInputs) { in.Dir = "shop-web" },
	} {
		in := inputs()
		change(&in)
		if in.Key() == base {
			t.Errorf("%s left the key as it was", name)
		}
	}
}

func TestTheDependencyFilesAreLockfilesDockerfilesComposeFilesAndTheRootMakefile(t *testing.T) {
	for _, p := range []string{
		"package-lock.json", "web/yarn.lock", "pnpm-lock.yaml", "bun.lockb", "go.sum", "Cargo.lock", "Gemfile.lock",
		"poetry.lock", "uv.lock", "composer.lock", "ios/Podfile.lock", "android/gradle.lockfile", "Package.resolved",
		"Dockerfile", "images/api/Dockerfile", "Dockerfile.dev", "api.Dockerfile", "compose.yaml", "docker-compose.yml",
		"deploy/docker-compose.override.yml", "Makefile",
	} {
		if !domain.DependencyFile(p) {
			t.Errorf("%s is not read as a dependency file", p)
		}
	}
	for _, p := range []string{"README.md", "src/Makefile", "package.json", "go.mod", "compose.md", "docs/lockfiles.txt", "Dockerfile.md/x"} {
		if domain.DependencyFile(p) {
			t.Errorf("%s is read as a dependency file", p)
		}
	}
}

func at(h int) time.Time { return time.Date(2026, 11, 1, h, 0, 0, 0, time.UTC) }

func row(key string, phase domain.WarmPhase, queued, built int) domain.WarmRow {
	r := domain.WarmRow{Repo: shopRepo, Machine: "m1", Key: key, Phase: phase, Branch: "main", Commit: "8d1e04f9c2", QueuedAt: at(queued)}
	if phase == domain.WarmReady {
		r.BuiltAt = at(built)
	}
	if phase == domain.WarmFailed {
		r.Failure = "make: *** [setup] Error 2\nnpm ERR! 404"
	}
	return r
}

func TestATaskStartsFromTheNewestReadyWarmStateAndSaysSoInOneLine(t *testing.T) {
	rows := []domain.WarmRow{row("aaaaaa11", domain.WarmReady, 1, 2), row("3f9a2c99", domain.WarmReady, 3, 4), row("cccccc", domain.WarmQueued, 5, 0)}
	p := domain.PickWarm(rows, true, "")
	if p.Use == nil || p.Use.Key != "3f9a2c99" || p.Failed != nil {
		t.Fatalf("pick = %+v", p)
	}
	if got, want := p.Line(at(4).Add(50*time.Hour)), "Warm state 3f9a2c from main at 8d1e04f, built 2 days ago"; got != want {
		t.Errorf("line %q, want %q", got, want)
	}
}

func TestANewerFailedBuildKeepsTheLastReadyStateAndTheLineSaysWhy(t *testing.T) {
	rows := []domain.WarmRow{row("bbbbbb", domain.WarmFailed, 0, 0), row("3f9a2c", domain.WarmReady, 1, 2), row("dddddd", domain.WarmFailed, 3, 0)}
	p := domain.PickWarm(rows, true, "")
	if p.Use == nil || p.Use.Key != "3f9a2c" || p.Failed == nil || p.Failed.Key != "dddddd" {
		t.Fatalf("pick = %+v", p)
	}
	line := p.Line(at(3))
	if !strings.Contains(line, "Warm state 3f9a2c") || !strings.Contains(line, "A newer build, dddddd, failed: make: *** [setup] Error 2 npm ERR! 404") {
		t.Errorf("line %q", line)
	}
	if older := domain.PickWarm(rows[:2], true, ""); older.Failed != nil {
		t.Errorf("a failure older than the state used is named: %+v", older.Failed)
	}
}

func TestALongFailureIsCutAtAWordInTheLineAndFollowsInFull(t *testing.T) {
	reason := "check out: " + strings.Repeat("fatal: could not read; ", 12) + "clone of 'git@example.org:org/lib.git' into submodule path '/workspace/lib' failed"
	f := row("abcdef", domain.WarmFailed, 1, 0)
	f.Failure = reason
	first, rest, _ := strings.Cut(domain.PickWarm([]domain.WarmRow{f}, true, "").Line(at(5)), "\n")
	if !strings.HasSuffix(first, "…") || strings.Contains(first, "'git@") {
		t.Errorf("the line is not cut before the word that crosses its end: %q", first)
	}
	if rest != reason {
		t.Errorf("the full reason after the line is %q, want %q", rest, reason)
	}
	f.Failure = "make: *** [setup] Error 2"
	if line := domain.PickWarm([]domain.WarmRow{f}, true, "").Line(at(5)); strings.Contains(line, "\n") || strings.Contains(line, "…") {
		t.Errorf("a short failure is cut or repeated: %q", line)
	}
}

func TestAWarmStateBuiltOnAnOlderBoxImageIsNotUsedAndTheLineSaysWhy(t *testing.T) {
	old := row("3f9a2c", domain.WarmReady, 1, 2)
	old.Box = "sha256:old"
	p := domain.PickWarm([]domain.WarmRow{old, row("dddddd", domain.WarmQueued, 3, 0)}, true, "sha256:new")
	if p.Use != nil || p.Line(at(5)) != "Cold: the warm state was built with an older Box image; rebuilding" {
		t.Fatalf("use %v, line %q", p.Use, p.Line(at(5)))
	}
	for name, box := range map[string]string{"the same image": "sha256:old", "an image the machine has not named": ""} {
		if p := domain.PickWarm([]domain.WarmRow{old}, true, box); p.Use == nil || p.Use.Key != "3f9a2c" {
			t.Errorf("%s: pick = %+v", name, p)
		}
	}
	unknown := row("aaaaaa", domain.WarmReady, 1, 2)
	if p := domain.PickWarm([]domain.WarmRow{unknown}, true, "sha256:new"); p.Use == nil {
		t.Errorf("a state that never named its Box image is not used: %+v", p)
	}
}

func TestATaskWithNoReadyWarmStateStartsColdAndSaysWhy(t *testing.T) {
	cases := map[string]struct {
		rows   []domain.WarmRow
		warmOK bool
		want   string
	}{
		"none":            {nil, true, "Cold: no warm state for this repository on this machine yet"},
		"first building":  {[]domain.WarmRow{row("a", domain.WarmBuilding, 1, 0)}, true, "Cold: the first warm state for this repository on this machine is still building"},
		"only failed":     {[]domain.WarmRow{row("abcdef", domain.WarmFailed, 1, 0)}, true, "Cold: the warm build for this repository on this machine failed. A newer build, abcdef, failed: make"},
		"an older runner": {[]domain.WarmRow{row("a", domain.WarmReady, 1, 2)}, false, "Cold: this machine's runner is too old to start from a warm state"},
	}
	for name, c := range cases {
		p := domain.PickWarm(c.rows, c.warmOK, "")
		if p.Use != nil || !strings.HasPrefix(p.Line(at(5)), c.want) {
			t.Errorf("%s: use %v, line %q, want %q", name, p.Use, p.Line(at(5)), c.want)
		}
	}
}

func TestEachBuildOfAWarmStateHasOneNameNoTaskHas(t *testing.T) {
	a := row("k1", domain.WarmQueued, 1, 0)
	b := a
	b.Phase, b.QueuedAt = domain.WarmBuilding, at(9)
	if a.Build() != b.Build() || !domain.IsWarmBuild(a.Build()) || domain.IsWarmBuild("42") {
		t.Errorf("build names %s, %s", a.Build(), b.Build())
	}
	other := a
	other.Machine = "m2"
	if other.Build() == a.Build() {
		t.Error("two machines share a build name")
	}
}
