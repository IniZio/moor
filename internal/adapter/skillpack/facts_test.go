package skillpack

import (
	"reflect"
	"testing"
	"testing/fstest"
)

const seedSkill = `---
name: seed-data
description: - not a fact, front matter
---
# Seed data

- The teacher login is t1@example.com. <!-- from: task/41, kind: repo -->
- Use npm ci, the registry mirror is refused. <!-- from: task/42, kind: workaround https://github.com/example-org/moor/issues/7 -->
- Nobody said where this one came from.
- A workaround with no issue. <!-- from: task/43, kind: workaround -->
- Named by its kind only. <!-- kind: workaround https://github.com/example-org/moor/issues/9 -->

~~~sh
- not a fact, inside code
~~~
1. Numbered and bare.
`

func TestReadFactsListsWorkaroundsWhetherOrNotTheyNameATaskAndNeverFlagsALine(t *testing.T) {
	files := fstest.MapFS{
		"repos/github.com/example-org/shop-web/seed-data/SKILL.md": {Data: []byte(seedSkill)},
		"repos/github.com/example-org/shop-web/setup":              {Data: []byte("- not markdown\n")},
		"skills/review/SKILL.md":                                   {Data: []byte("- a team skill is not a repository fact\n")},
	}
	got, err := ReadFacts(files)
	if err != nil {
		t.Fatal(err)
	}
	file := "repos/github.com/example-org/shop-web/seed-data/SKILL.md"
	want := []Fact{
		{File: file, Line: 8, Issue: "https://github.com/example-org/moor/issues/7"},
		{File: file, Line: 11, Issue: "https://github.com/example-org/moor/issues/9"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadFactsOfAFileOfBareListItemsFindsNothing(t *testing.T) {
	file := "repos/github.com/example-org/shop-web/" + NotesFile
	got, err := ReadFacts(fstest.MapFS{file: {Data: []byte("# Team notes\n\n- Subjects read [WP-n] area: what.\n- Never bump hylid-bridge.\n1. A numbered one.\n")}})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v; want nothing", got, err)
	}
}

func TestReadFactsOfAHomeWithNoRepositoryFoldersFindsNothing(t *testing.T) {
	got, err := ReadFacts(fstest.MapFS{"tasks/a.yaml": {Data: []byte("name: a\n")}})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v; want nothing", got, err)
	}
}
