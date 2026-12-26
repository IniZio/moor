package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// linkRepo is a git repository whose commits the tests write, a value starting "link:" making a symbolic link.
type linkRepo struct {
	t   *testing.T
	dir string
}

func newLinkRepo(t *testing.T) linkRepo {
	t.Helper()
	r := linkRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r linkRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// commit writes the files, an empty value removing one, commits and gives the setup files of the commit as the Box lists them.
func (r linkRepo) commit(files map[string]string) map[string]string {
	r.t.Helper()
	for f, text := range files {
		p := filepath.Join(r.dir, f)
		_ = os.Remove(p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		var err error
		if target, ok := strings.CutPrefix(text, "link:"); ok {
			err = os.Symlink(target, p)
		} else if text != "" {
			err = os.WriteFile(p, []byte(text), 0o644)
		}
		if err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("add", "-A")
	r.git("commit", "-qm", "c", "--allow-empty")
	cmd := exec.Command("sh", "-c", treeListing)
	cmd.Dir = r.dir
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("list the tree: %v", err)
	}
	got := map[string]string{}
	for _, f := range setupFiles(string(out)) {
		got[f.Path] = f.Blob
	}
	return got
}

func TestALinkedLockfileIsRecordedByTheFileItPointsAtSoAChangeThereRunsSetup(t *testing.T) {
	r := newLinkRepo(t)
	before := r.commit(map[string]string{"shared/lock.json": "{\"v\": 1}\n", "package-lock.json": "link:shared/lock.json", "src/a.js": "1\n"})
	after := r.commit(map[string]string{"shared/lock.json": "{\"v\": 2}\n"})
	source := r.commit(map[string]string{"src/a.js": "2\n"})
	if before["package-lock.json"] == "" || before["package-lock.json"] == after["package-lock.json"] {
		t.Errorf("package-lock.json recorded as %q, then %q after its target changed, want two different records", before["package-lock.json"], after["package-lock.json"])
	}
	if source["package-lock.json"] != after["package-lock.json"] {
		t.Errorf("a change of a source file changed the lockfile's record: %q, then %q", after["package-lock.json"], source["package-lock.json"])
	}
	built := &domain.SetupRecord{Line: "make setup", Files: files(before)}
	if v := domain.SetupSkip(true, built, domain.SetupRecord{Line: "make setup", Files: files(after)}); v.Skip || v.Why != "package-lock.json differs from the prepared state" {
		t.Errorf("after the target changed: %+v, want setup run for package-lock.json", v)
	}
}

func files(m map[string]string) []domain.DepFile {
	var out []domain.DepFile
	for p, b := range m {
		out = append(out, domain.DepFile{Path: p, Blob: b})
	}
	return out
}

func TestAChainOfLinksIsFollowedToItsEndAndALoopIsRecordedAsOne(t *testing.T) {
	r := newLinkRepo(t)
	one := r.commit(map[string]string{"shared/v/lock.json": "1\n", "shared/lock.json": "link:v/lock.json", "web/package-lock.json": "link:../shared/lock.json"})
	two := r.commit(map[string]string{"shared/v/lock.json": "2\n"})
	if one["web/package-lock.json"] == two["web/package-lock.json"] || !strings.HasPrefix(two["web/package-lock.json"], "link shared/v/lock.json ") {
		t.Errorf("through two links: %q, then %q, want the end file named and its change seen", one["web/package-lock.json"], two["web/package-lock.json"])
	}
	loop := r.commit(map[string]string{"shared/lock.json": "link:../web/package-lock.json"})
	if got := loop["web/package-lock.json"]; !strings.HasSuffix(got, "more than 40 links") {
		t.Errorf("a loop recorded as %q, want it said to be more than 40 links", got)
	}
}

func TestALinkThatLeavesTheTreeOrPointsAtNothingIsRecordedAsSuchAndAChangeOfThatIsAChange(t *testing.T) {
	r := newLinkRepo(t)
	out := r.commit(map[string]string{"package-lock.json": "link:../outside/lock.json"})
	if got := out["package-lock.json"]; got != "link ../outside/lock.json: leaves the repository" {
		t.Errorf("a link out of the tree recorded as %q", got)
	}
	abs := r.commit(map[string]string{"package-lock.json": "link:/etc/lock.json"})
	if got := abs["package-lock.json"]; got != "link /etc/lock.json: leaves the repository" {
		t.Errorf("an absolute link recorded as %q", got)
	}
	dangling := r.commit(map[string]string{"package-lock.json": "link:shared/lock.json"})
	if got := dangling["package-lock.json"]; got != "link shared/lock.json: points at nothing" {
		t.Errorf("a dangling link recorded as %q", got)
	}
	landed := r.commit(map[string]string{"shared/lock.json": "1\n"})
	if landed["package-lock.json"] == dangling["package-lock.json"] {
		t.Error("the file a dangling link names appeared and its record stayed")
	}
}

func TestAFolderLinkCountsItsFilesAsThePatchFolderRuleCountsAFolder(t *testing.T) {
	r := newLinkRepo(t)
	one := r.commit(map[string]string{"shared/patches/react+1.patch": "one\n", "app/patches": "link:../shared/patches"})
	two := r.commit(map[string]string{"shared/patches/react+1.patch": "two\n"})
	if one["app/patches/react+1.patch"] == "" || one["app/patches/react+1.patch"] == two["app/patches/react+1.patch"] {
		t.Errorf("a patch through a folder link: %q, then %q, want it recorded and its change seen", one["app/patches/react+1.patch"], two["app/patches/react+1.patch"])
	}
	if one["app/patches"] != "link shared/patches/" {
		t.Errorf("the folder link recorded as %q", one["app/patches"])
	}
	gone := r.commit(map[string]string{"shared/patches/react+1.patch": ""})
	if gone["app/patches"] != "link ../shared/patches: points at nothing" {
		t.Errorf("a folder link whose folder went recorded as %q", gone["app/patches"])
	}
}

func TestTheBoxSettingsDigestChangesWithAVariableOrTheFolderAndHoldsNoValue(t *testing.T) {
	base := boxSettings([]string{"BOX_ENV=SETUPENV CI", "SETUPENV=a", "CI=1", "HTTPS_PROXY=http://x:p1@10.0.0.2:8080"}, "shop")
	for _, c := range []struct {
		name string
		env  []string
		dir  string
		same bool
	}{
		{"the same in another order, another proxy password", []string{"CI=1", "HTTPS_PROXY=http://x:p2@10.0.0.9:8080", "SETUPENV=a", "BOX_ENV=CI SETUPENV"}, "shop", true},
		{"a changed value with the same names", []string{"BOX_ENV=SETUPENV CI", "SETUPENV=b", "CI=1"}, "shop", false},
		{"an added name", []string{"BOX_ENV=SETUPENV CI EXTRA", "SETUPENV=a", "CI=1", "EXTRA="}, "shop", false},
		{"a removed name", []string{"BOX_ENV=SETUPENV", "SETUPENV=a", "CI=1"}, "shop", false},
		{"another folder", []string{"BOX_ENV=SETUPENV CI", "SETUPENV=a", "CI=1"}, "web", false},
		{"no settings, as a built state has", nil, "shop", false},
	} {
		if got := boxSettings(c.env, c.dir); (got == base) != c.same {
			t.Errorf("%s: digest the same %v, want %v", c.name, got == base, c.same)
		}
	}
	if strings.Contains(base, "SETUPENV") || len(base) != 64 {
		t.Errorf("digest %q, want 64 hex characters and no name or value", base)
	}
}
