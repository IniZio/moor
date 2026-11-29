package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

const lockSHA = "0123456789abcdef0123456789abcdef01234567"

func TestALockEntryNamesARepositoryAFullCommitAndAFolder(t *testing.T) {
	pins, problems := yamlfile.SkillsLock([]byte(`skills:
  - repository: github.com/example-org/shared-skills
    commit: ` + lockSHA + `
    path: security/check-cve
  - repository: example-org/one-skill
    commit: ` + strings.ToUpper(lockSHA) + `
    path: .
    name: audit-dependencies
`))
	if len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	want := []yamlfile.SkillPin{
		{Repo: domain.Repo{Host: "github.com", Path: "example-org/shared-skills"}, Commit: lockSHA, Path: "security/check-cve", Name: "check-cve"},
		{Repo: domain.Repo{Host: "github.com", Path: "example-org/one-skill"}, Commit: lockSHA, Path: ".", Name: "audit-dependencies"},
	}
	if len(pins) != len(want) || pins[0] != want[0] || pins[1] != want[1] {
		t.Fatalf("pins %+v, want %+v", pins, want)
	}
}

func TestABadLockEntryIsRefusedWithItsReasonAndTheOthersStay(t *testing.T) {
	entry := func(fields string) string { return "  - " + strings.ReplaceAll(fields, "\n", "\n    ") + "\n" }
	good := "repository: github.com/example-org/shared-skills\ncommit: " + lockSHA + "\npath: check-cve"
	tests := map[string]struct{ entry, want string }{
		"a branch":           {"repository: github.com/example-org/s\ncommit: main\npath: a", "commit must be a full 40-character commit hash, not a branch or tag"},
		"a short commit":     {"repository: github.com/example-org/s\ncommit: 0123456\npath: a", "commit must be a full 40-character commit hash"},
		"a branch key":       {"repository: github.com/example-org/s\ncommit: " + lockSHA + "\npath: a\nbranch: main", "field branch not found"},
		"no repository":      {"commit: " + lockSHA + "\npath: a", "repository is missing"},
		"another forge":      {"repository: gitlab.com/example-org/s\ncommit: " + lockSHA + "\npath: a", "is not github.com/owner/name"},
		"a path up":          {"repository: github.com/example-org/s\ncommit: " + lockSHA + "\npath: ../a", "path must be a folder inside the repository"},
		"an absolute path":   {"repository: github.com/example-org/s\ncommit: " + lockSHA + "\npath: /a", "path must be a folder inside the repository"},
		"the root unnamed":   {"repository: github.com/example-org/s\ncommit: " + lockSHA + "\npath: .", "name is needed when path is the repository's root"},
		"a name used before": {good, "the name check-cve is already used by entry 1"},
	}
	for name, tc := range tests {
		pins, problems := yamlfile.SkillsLock([]byte("skills:\n" + entry(good) + entry(tc.entry)))
		if len(pins) != 1 || pins[0].Name != "check-cve" {
			t.Errorf("%s: pins %+v, want the good entry only", name, pins)
		}
		if len(problems) != 1 || !strings.HasPrefix(problems[0], "entry 2: ") || !strings.Contains(problems[0], tc.want) {
			t.Errorf("%s: problems %q, want one for entry 2 that says %q", name, problems, tc.want)
		}
	}
}

func TestALockThatIsNotYAMLIsOneProblem(t *testing.T) {
	pins, problems := yamlfile.SkillsLock([]byte("skills: [\n"))
	if len(pins) != 0 || len(problems) != 1 || !strings.HasPrefix(problems[0], "it is not valid YAML") {
		t.Errorf("pins %+v, problems %q", pins, problems)
	}
}
