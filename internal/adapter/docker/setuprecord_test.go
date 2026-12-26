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
	return domain.SetupRecord{Line: "make setup", Files: setupFiles("\x00" + tree(n)), Settings: boxSettings([]string{"BOX_ENV=CI NODE_ENV", "CI=1", "NODE_ENV=test"}, "shop")}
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
