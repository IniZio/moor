package skillpack_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/skillpack"
)

func TestPinnedSkillsJoinTheHomesAndTheHomesOwnFolderWinsAClash(t *testing.T) {
	home := build(file("skills/check-cve/SKILL.md", "home"), file("skills/notes/SKILL.md", "notes"))
	pinned := func(name, body string) skillpack.Pack {
		b := skillpack.NewBuilder()
		b.AddAs(name, "SKILL.md", file("security/"+name+"/SKILL.md", body))
		b.AddAs(name, "run.sh", file("security/"+name+"/run.sh", "echo\n"))
		return b.Pack()
	}
	got := home.With(pinned("check-cve", "pinned"), pinned("audit-dependencies", "audit"), skillpack.Pack{Problem: "The pinned skill x is not placed: gone."})
	if strings.Join(got.Names, ",") != "audit-dependencies,check-cve,notes" {
		t.Fatalf("names %v", got.Names)
	}
	m := members(t, got.Archive)
	if m["check-cve/SKILL.md"].body != "home" || m["audit-dependencies/SKILL.md"].body != "audit" || m["audit-dependencies/run.sh"].body != "echo\n" || len(m) != 4 {
		t.Errorf("archive %v", m)
	}
	for _, want := range []string{"The pinned skill check-cve is not placed: skills/check-cve in the home has its name.", "The pinned skill x is not placed: gone."} {
		if !strings.Contains(got.Problem, want) {
			t.Errorf("problem %q lacks %q", got.Problem, want)
		}
	}
}
