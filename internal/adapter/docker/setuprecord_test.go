package docker

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// tree is a NUL-separated git ls-tree of a repository with n patch files and a lockfile.
func tree(n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "100644 blob %040d\tpackage-lock.json\x00", 1)
	fmt.Fprintf(&b, "100644 blob %040d\tsrc/main.go\x00", 2)
	for i := range n {
		fmt.Fprintf(&b, "100644 blob %040d\tapp/patches/react-native-module-%03d+1.2.3.patch\x00", i+3, i)
	}
	return b.String()
}

// record is the record of a state set up with make setup on tree(n), whose Box has two variables.
func record(n int) domain.SetupRecord {
	return domain.SetupRecord{Line: "make setup", Files: setupFiles("\x00" + tree(n)), Dir: "shop", Vars: boxVars([]string{"BOX_ENV=CI NODE_ENV", "CI=1", "NODE_ENV=test"})}
}

func TestTheRecordKeepsPatchFilesAndEnvTemplatesAndNotSources(t *testing.T) {
	var files []string
	for _, f := range setupFiles("\x00" + tree(2) + "100644 blob " + strings.Repeat("a", 40) + "\t.env.example\x00100644 blob " + strings.Repeat("b", 40) + "\t.env\x00") {
		files = append(files, f.Path)
	}
	want := "package-lock.json app/patches/react-native-module-000+1.2.3.patch app/patches/react-native-module-001+1.2.3.patch .env.example"
	if got := strings.Join(files, " "); got != want {
		t.Errorf("record files %q, want %q", got, want)
	}
}

func TestARecordOverTheCapIsLeftOutSoTheStateAlwaysRunsSetupAndHundredsOfPatchesFit(t *testing.T) {
	fits, err := encodeRecord(record(300))
	if err != nil || fits == "" || len(fits) > maxRecord {
		t.Fatalf("300 patch files: record of %d bytes, %v, want one under %d", len(fits), err, maxRecord)
	}
	var rec domain.SetupRecord
	if err := json.Unmarshal([]byte(fits), &rec); err != nil || len(rec.Files) != 301 {
		t.Fatalf("300 patch files: %d files, %v, want 301", len(rec.Files), err)
	}
	over, err := encodeRecord(record(3000))
	if err != nil || over != "" {
		t.Fatalf("3000 patch files: record of %d bytes, %v, want none", len(over), err)
	}
	// With no record the state's Built is nil, and the runner always runs setup on it.
	if v := domain.SetupSkip(true, nil, domain.SetupRecord{Line: "make setup"}); v.Skip {
		t.Error("a state with no record skipped setup")
	}
}

func TestTheBoxVariablesNameWhichDifferAndTheRecordHoldsNoValue(t *testing.T) {
	const planted = "planted-7f3a9c@users.example.org"
	built := domain.SetupRecord{Line: "make setup", Dir: "shop", Vars: boxVars([]string{"BOX_ENV=SETUPENV CI GIT_AUTHOR_EMAIL", "SETUPENV=a", "CI=1", "GIT_AUTHOR_EMAIL=" + planted, "HTTPS_PROXY=http://x:p1@10.0.0.2:8080"})}
	for _, c := range []struct {
		name, dir, why string
		env            []string
	}{
		{"the same in another order, another proxy password", "shop", domain.SetupSkipped, []string{"CI=1", "HTTPS_PROXY=http://x:p2@10.0.0.9:8080", "GIT_AUTHOR_EMAIL=" + planted, "SETUPENV=a", "BOX_ENV=CI GIT_AUTHOR_EMAIL SETUPENV"}},
		{"a changed value with the same names", "shop", "the Box variables differ from the prepared state's (changed SETUPENV)", []string{"BOX_ENV=SETUPENV CI GIT_AUTHOR_EMAIL", "SETUPENV=b", "CI=1", "GIT_AUTHOR_EMAIL=" + planted}},
		{"an added name", "shop", "the Box variables differ from the prepared state's (added EXTRA)", []string{"BOX_ENV=SETUPENV CI GIT_AUTHOR_EMAIL EXTRA", "SETUPENV=a", "CI=1", "GIT_AUTHOR_EMAIL=" + planted, "EXTRA="}},
		{"two removed, one changed", "shop", "the Box variables differ from the prepared state's (removed CI, GIT_AUTHOR_EMAIL; changed SETUPENV)", []string{"BOX_ENV=SETUPENV", "SETUPENV=b", "CI=1"}},
		{"another folder", "web", "the work tree's folder differs from the one the prepared state was set up in", []string{"BOX_ENV=SETUPENV CI GIT_AUTHOR_EMAIL", "SETUPENV=a", "CI=1", "GIT_AUTHOR_EMAIL=" + planted}},
		{"no variables, as a build before ProtoWarmEnv has", "shop", "the Box variables differ from the prepared state's (removed CI, GIT_AUTHOR_EMAIL, SETUPENV)", nil},
	} {
		now := domain.SetupRecord{Line: "make setup", Dir: c.dir, Vars: boxVars(c.env)}
		if got := domain.SetupSkip(true, &built, now); got.Why != c.why {
			t.Errorf("%s: %q, want %q", c.name, got.Why, c.why)
		}
	}
	label, err := encodeRecord(built)
	if err != nil || !strings.Contains(label, "GIT_AUTHOR_EMAIL") || strings.Contains(label, planted) || strings.Contains(label, "p1@") {
		t.Errorf("the record %q, %v, want the variables' names and none of their values", label, err)
	}
	if change := labelChange(labelWarmSetup, label); strings.Contains(change, planted) {
		t.Errorf("the commit change %q holds a value", change)
	}
}

func TestTheRecordsLabelKeepsEachDollarAsDockerfileLabelsExpandThem(t *testing.T) {
	got := labelChange(labelWarmSetup, `{"Line":"cd $HOME && echo ${GH_REPO:-unset}"}`)
	want := `LABEL moor.warm.setup="{\"Line\":\"cd \$HOME && echo \${GH_REPO:-unset}\"}"`
	if got != want {
		t.Errorf("change %s, want %s", got, want)
	}
}
