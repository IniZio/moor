package githome_test

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/githome/githometest"
)

func blob(text string) string {
	return plumbing.ComputeHash(plumbing.BlobObject, []byte(text)).String()
}

func TestRevertGivesEachChangedFileAsItWasBefore(t *testing.T) {
	srv := githometest.New(t, repoPath, "tok")
	from := commit(t, srv, "main", map[string]string{"tasks/a.yaml": "name: a\n", "skills/s/SKILL.md": "old", "README.md": "same"})
	to, err := srv.CommitMessage("main", "Tighter skills (#12)", map[string]string{"tasks/a.yaml": "name: a\n", "skills/s/SKILL.md": "new", "skills/t/SKILL.md": "added", "README.md": "same"})
	if err != nil {
		t.Fatal(err)
	}
	remote := githome.Remote{URL: srv.URL() + "/" + repoPath + ".git", Token: "tok"}
	got, err := githome.Revert(context.Background(), remote, from, to)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Path < got[j].Path })
	want := []githome.RevertFile{{Path: "skills/s/SKILL.md", Text: "old", BaseBlob: blob("new")}, {Path: "skills/t/SKILL.md", Gone: true, BaseBlob: blob("added")}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("revert %+v, want %+v", got, want)
	}
	if snap, err := githome.Fetch(context.Background(), remote); err != nil || snap.Message != "Tighter skills (#12)" {
		t.Fatalf("the snapshot's message %q, %v", snap.Message, err)
	}
}
