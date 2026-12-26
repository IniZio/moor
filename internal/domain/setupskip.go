package domain

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// SetupRecord is the setup line a prepared state ran and the setup inputs of its commit, carried by the state itself.
// Settings is a digest of what else the line ran with that the state's key does not hash: the variables the Box settings
// set and the work tree's folder. It is a digest, never the values, as anyone who can read the image reads the record.
type SetupRecord struct {
	Line     string
	Files    []DepFile
	Settings string
}

// SetupVerdict says whether a Box from a prepared state leaves the setup line out, and why in plain words.
type SetupVerdict struct {
	Skip bool
	Why  string
}

// SetupSkipped is why a setup line was left out.
const SetupSkipped = "the prepared state was built from the same dependency files and setup line"

// SetupSkip leaves the line out only when the key matched, the line and the Box settings are the state's and no setup
// input was added, removed or changed. Any doubt runs it: a check on stale dependencies reported as fresh is worse than
// two minutes of setup.
func SetupSkip(keyMatched bool, built *SetupRecord, now SetupRecord) SetupVerdict {
	switch {
	case !keyMatched:
		return SetupVerdict{Why: "the prepared state is not the newest for this repository"}
	case built == nil:
		return SetupVerdict{Why: "the prepared state has no record of how it was set up"}
	case built.Line != now.Line:
		return SetupVerdict{Why: "the setup line differs from the one the prepared state ran"}
	case built.Settings != now.Settings:
		return SetupVerdict{Why: "the Box settings differ from the ones the prepared state was set up with"}
	}
	differ := differing(built.Files, now.Files)
	if len(differ) == 0 {
		return SetupVerdict{Skip: true, Why: SetupSkipped}
	}
	why := differ[0] + " differs from the prepared state"
	if n := len(differ) - 1; n > 0 {
		why += fmt.Sprintf(", and %d more", n)
	}
	return SetupVerdict{Why: why}
}

func differing(a, b []DepFile) []string {
	in := map[string]string{}
	for _, f := range a {
		in[f.Path] = f.Blob
	}
	var out []string
	for _, f := range b {
		if blob, ok := in[f.Path]; !ok || blob != f.Blob {
			out = append(out, f.Path)
		}
		delete(in, f.Path)
	}
	for p := range in {
		out = append(out, p)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// setupInputNames are makefiles, runtime pins and package manifests, by name at any depth.
var setupInputNames = []string{
	"Makefile", "makefile", "GNUmakefile", ".tool-versions", "mise.toml", ".mise.toml", ".nvmrc", ".node-version",
	".python-version", ".ruby-version", ".java-version", ".sdkmanrc", ".go-version", "rust-toolchain", "rust-toolchain.toml",
	"go.mod", "go.work", "package.json", "pnpm-workspace.yaml", ".npmrc", ".yarnrc", ".yarnrc.yml", "pyproject.toml",
	"Pipfile", "setup.py", "setup.cfg", "Gemfile", "Podfile", "Cargo.toml", "composer.json", "pubspec.yaml", "build.gradle",
	"build.gradle.kts", "settings.gradle", "settings.gradle.kts", "gradle-wrapper.properties", "Brewfile",
	".env.example", ".env.sample", ".env.template",
}

// setupInputFolders are folders whose files, at any depth, a setup line applies: patch-package, pnpm and yarn read patches/.
// npm's lockfile does not record them, so a skip would leave old installs behind an edited patch.
var setupInputFolders = []string{"patches"}

// SetupInput says whether a file is one a setup line plainly reads: a dependency file, makefile, pin, manifest, patch or
// env template (.env.<name>.example). A real .env is not tracked by convention and is never one.
func SetupInput(p string) bool {
	base := path.Base(p)
	switch {
	case DependencyFile(p), slices.Contains(setupInputNames, base), strings.HasSuffix(base, ".mk"):
		return true
	case strings.HasPrefix(base, ".env.") && strings.HasSuffix(base, ".example"):
		return true
	case SetupInputFolder(path.Dir(p)):
		return true
	}
	return strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt")
}

// SetupInputFolder says whether every file below the folder p, at any depth, is a setup input: p is or sits in a patches/.
func SetupInputFolder(p string) bool {
	return slices.ContainsFunc(strings.Split(p, "/"), func(d string) bool { return slices.Contains(setupInputFolders, d) })
}
