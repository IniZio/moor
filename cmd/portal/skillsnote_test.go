package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
)

// fixedSource gives every task the same skills, or the same failure.
type fixedSource struct {
	set skillSet
	err error
}

func (f fixedSource) SkillsAt(domain.Commit) (skillSet, error) { return f.set, f.err }

// placedNotes are the texts of a task's notes about the skills the desk got.
func placedNotes(t *testing.T, a *app, id string) []string {
	t.Helper()
	_, db := a.tasks()
	rows, err := db.EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil && strings.HasPrefix(n.Text, domain.PhaseSkillsPlaced) {
			out = append(out, n.Text)
		}
	}
	return out
}

func fetchFrom(t *testing.T, a *app, src skillSource) (string, error) {
	t.Helper()
	id := runningPlain(t, a, "")
	svc, db := a.tasks()
	_, err := newSkills(config{secretKey: a.key}, db, svc, src).Skills(context.Background(), domain.TaskID(id), a.taskToken(id))
	return id, err
}

func packOfSkills(names ...string) skillpack.Pack {
	b := skillpack.NewBuilder()
	for _, n := range names {
		b.Add(skillpack.File{Path: "skills/" + n + "/SKILL.md", Size: 1, Read: func() ([]byte, error) { return []byte("x"), nil }})
	}
	return b.Pack()
}

const commit = "9d8c7b6a5f4e3d2c1b0a9d8c7b6a5f4e3d2c1b0a"

func TestTheTaskSaysWhichSkillsTheDeskGotAtWhichHomeCommitAndWhichPinsWereRefused(t *testing.T) {
	a := newApp(t).withRepos()
	pack := packOfSkills("dependency-audit", "deploy-notes").With(skillpack.Pack{Problem: "The pinned skill example-org/skills/lint@3f2a1b0 is not placed: example-org/skills is not an allowed repository."})
	id, err := fetchFrom(t, a, fixedSource{set: skillSet{Pack: pack, Commit: commit, Exact: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := "skills placed: dependency-audit, deploy-notes at 9d8c7b6\nThe pinned skill example-org/skills/lint@3f2a1b0 is not placed: example-org/skills is not an allowed repository."
	if got := placedNotes(t, a, id); len(got) != 1 || got[0] != want {
		t.Errorf("notes = %q, want %q", got, want)
	}
}

func TestTheTaskSaysWhyNoSkillsWerePlaced(t *testing.T) {
	for name, c := range map[string]struct {
		src  skillSource
		want string
	}{
		"the home has none": {fixedSource{set: skillSet{Commit: commit, Exact: true}}, "skills placed: none, the home has none at 9d8c7b6"},
		"a file over a limit": {
			fixedSource{set: skillSet{Pack: skillpack.Pack{Problem: "The skills are not placed: skills/big/dump.txt is 513 KiB, over the cap of 512 KiB for one file."}, Commit: commit, Exact: true}},
			"skills placed: none at 9d8c7b6\nThe skills are not placed: skills/big/dump.txt is 513 KiB, over the cap of 512 KiB for one file.",
		},
		"the home is not fetched": {fixedSource{err: errHomeNotFetched}, "skills placed: none, the team home has not been fetched yet"},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApp(t).withRepos()
			id, err := fetchFrom(t, a, c.src)
			if (err != nil) != errors.Is(c.src.(fixedSource).err, errHomeNotFetched) {
				t.Fatalf("the fetch gave %v", err)
			}
			if got := placedNotes(t, a, id); len(got) != 1 || got[0] != c.want {
				t.Errorf("notes = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheDeskFetchingTwiceLeavesOneNoteAndTheRepositorysNotesAreNamed(t *testing.T) {
	a := newApp(t, withHome(writeHome(t, map[string]string{
		"skills/dependency-audit/SKILL.md":               auditSkill,
		"repos/github.com/example-org/shop-web/SKILL.md": shopNotes,
	}))).withRepos()
	id := runningPlain(t, a, "")
	for range 2 {
		a.do(skillsReq(id, a.taskToken(id))).has(t, http.StatusOK)
	}
	if got := placedNotes(t, a, id); len(got) != 1 || got[0] != "skills placed: dependency-audit, repository-notes" {
		t.Errorf("notes = %q, want one naming the skill and the repository's notes, with no commit for a home folder", got)
	}
}
