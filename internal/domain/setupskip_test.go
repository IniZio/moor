package domain_test

import (
	"maps"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestASetupIsSkippedOnlyWhenTheKeyTheLineAndEveryDependencyFileMatch(t *testing.T) {
	files := []domain.DepFile{{Path: "web/package-lock.json", Blob: "b1"}, {Path: "Makefile", Blob: "b2"}, {Path: "api/go.sum", Blob: "b3"}}
	built := &domain.SetupRecord{Line: "make setup", Files: files}
	with := func(change func([]domain.DepFile) []domain.DepFile) []domain.DepFile {
		return change(append([]domain.DepFile(nil), files...))
	}
	for _, c := range []struct {
		name       string
		keyMatched bool
		built      *domain.SetupRecord
		line       string
		now        []domain.DepFile
		skip       bool
		why        string
	}{
		{"all the same, in another order", true, built, "make setup", with(func(f []domain.DepFile) []domain.DepFile { f[0], f[2] = f[2], f[0]; return f }), true, domain.SetupSkipped},
		{"the key did not match", false, built, "make setup", files, false, "the prepared state is not the newest for this repository"},
		{"a state with no record", true, nil, "make setup", files, false, "the prepared state has no record of how it was set up"},
		{"another setup line", true, built, "make setup-ci", files, false, "the setup line differs from the one the prepared state ran"},
		{"a changed lockfile", true, built, "make setup", with(func(f []domain.DepFile) []domain.DepFile { f[0].Blob = "b9"; return f }), false, "web/package-lock.json differs from the prepared state"},
		{"an added file", true, built, "make setup", with(func(f []domain.DepFile) []domain.DepFile {
			return append(f, domain.DepFile{Path: ".tool-versions", Blob: "b4"})
		}), false, ".tool-versions differs from the prepared state"},
		{"a removed file", true, built, "make setup", with(func(f []domain.DepFile) []domain.DepFile { return f[1:] }), false, "web/package-lock.json differs from the prepared state"},
		{"three files, one named", true, built, "make setup", with(func(f []domain.DepFile) []domain.DepFile {
			f[0].Blob, f[1].Blob, f[2].Blob = "x", "y", "z"
			return f
		}), false, "Makefile differs from the prepared state, and 2 more"},
		{"no files on either side", true, &domain.SetupRecord{Line: "make setup"}, "make setup", nil, true, domain.SetupSkipped},
		{"another folder", true, &domain.SetupRecord{Line: "make setup", Files: files, Dir: "web"}, "make setup", files, false, "the work tree's folder differs from the one the prepared state was set up in"},
		{"a state with a Box variable the start has not", true, &domain.SetupRecord{Line: "make setup", Files: files, Vars: map[string]string{"CI": "d1"}}, "make setup", files, false, "the Box variables differ from the prepared state's (removed CI)"},
	} {
		got := domain.SetupSkip(c.keyMatched, c.built, domain.SetupRecord{Line: c.line, Files: c.now})
		if got.Skip != c.skip || got.Why != c.why {
			t.Errorf("%s: got %+v, want skip %v, %q", c.name, got, c.skip, c.why)
		}
	}
}

func TestTheSetupInputsAreTheDependencyFilesAndTheFilesASetupLinePlainlyReads(t *testing.T) {
	for _, p := range []string{
		"package-lock.json", "web/pnpm-lock.yaml", "Makefile", "Dockerfile",
		"web/Makefile", "build/tools.mk", "GNUmakefile", ".tool-versions", "mise.toml", ".mise.toml", "web/.nvmrc", ".node-version",
		".python-version", ".ruby-version", "rust-toolchain.toml", "go.mod", "package.json", "web/package.json",
		"pnpm-workspace.yaml", ".yarnrc.yml", "requirements.txt", "requirements-dev.txt", "pyproject.toml", "Gemfile",
		"ios/Podfile", "android/build.gradle", "android/gradle/wrapper/gradle-wrapper.properties", "Cargo.toml",
		"composer.json", "pubspec.yaml",
	} {
		if !domain.SetupInput(p) {
			t.Errorf("%s is not read as a setup input", p)
		}
	}
	for _, p := range []string{"README.md", "src/main.go", "web/src/App.tsx", "docs/requirements.md", "package.json.md"} {
		if domain.SetupInput(p) {
			t.Errorf("%s is read as a setup input", p)
		}
	}
	if !domain.SetupInputFolder("app/patches") || domain.SetupInputFolder("app/src") {
		t.Error("app/patches is not an input folder, or app/src is")
	}
}

func TestPatchFoldersAndEnvTemplatesAreSetupInputsAtAnyDepthAndNothingElseIs(t *testing.T) {
	for _, c := range []struct {
		path  string
		input bool
	}{
		{"app/patches/react-native+0.74.0.patch", true},
		{"backend/cms/patches/x.patch", true},
		{"patches/fix.patch", true},
		{"patches/deep/er/fix.patch", true},
		{"src/patches.go", false},
		{"docs/patches.md", false},
		{"mypatches/x.patch", false},
		{"backend/.env.example", true},
		{".env.example", true},
		{".env.sample", true},
		{"web/.env.template", true},
		{".env.production.example", true},
		{".env", false},
		{".env.local", false},
		{".env.production", false},
		{"backend/.env", false},
		{"example.env", false},
	} {
		if got := domain.SetupInput(c.path); got != c.input {
			t.Errorf("%s: setup input %v, want %v", c.path, got, c.input)
		}
	}
}

func TestAStateIsCurrentOnlyWhileNoBuildOfOtherInputsCameAfterIt(t *testing.T) {
	ready := row("3f9a2c", domain.WarmReady, 1, 2)
	for _, c := range []struct {
		name    string
		rows    []domain.WarmRow
		current bool
	}{
		{"alone", []domain.WarmRow{ready}, true},
		{"after an older state", []domain.WarmRow{row("aaaaaa", domain.WarmReady, 0, 1), ready}, true},
		{"a rebuild of the same inputs queued", []domain.WarmRow{ready, row(domain.RebuildKey("3f9a2c", at(3)), domain.WarmQueued, 3, 0)}, true},
		{"other inputs queued", []domain.WarmRow{ready, row("dddddd", domain.WarmQueued, 3, 0)}, false},
		{"other inputs failed", []domain.WarmRow{ready, row("dddddd", domain.WarmFailed, 3, 0)}, false},
	} {
		if got := domain.PickWarm(c.rows, true, "").Current; got != c.current {
			t.Errorf("%s: current %v, want %v", c.name, got, c.current)
		}
	}
	if domain.PickWarm(nil, true, "").Current {
		t.Error("a cold start is current")
	}
}

func TestTheBoxVariablesSkipOnlyWhenEachNameAndValueDigestMatchAndTheWhyNamesThem(t *testing.T) {
	live := map[string]string{"GH_TOKEN": "d1", "GH_REPO": "d2", "GIT_AUTHOR_NAME": "d3"}
	with := func(change func(map[string]string)) map[string]string {
		m := maps.Clone(live)
		change(m)
		return m
	}
	built := &domain.SetupRecord{Line: "make setup", Dir: "shop", Vars: live}
	for _, c := range []struct {
		name string
		now  map[string]string
		why  string
	}{
		{"the same variables", maps.Clone(live), domain.SetupSkipped},
		{"one more", with(func(m map[string]string) { m["NPM_TOKEN"] = "d4" }), "the Box variables differ from the prepared state's (added NPM_TOKEN)"},
		{"one fewer", with(func(m map[string]string) { delete(m, "GH_TOKEN") }), "the Box variables differ from the prepared state's (removed GH_TOKEN)"},
		{"one changed, two added", with(func(m map[string]string) { m["GH_REPO"], m["B"], m["A"] = "d9", "x", "y" }), "the Box variables differ from the prepared state's (added A, B; changed GH_REPO)"},
	} {
		got := domain.SetupSkip(true, built, domain.SetupRecord{Line: "make setup", Dir: "shop", Vars: c.now})
		if got.Skip != (c.why == domain.SetupSkipped) || got.Why != c.why {
			t.Errorf("%s: got %+v, want %q", c.name, got, c.why)
		}
	}
}
