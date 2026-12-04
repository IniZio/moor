package skillpack

import (
	"reflect"
	"strings"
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

~~~sh
- not a fact, inside code
~~~
1. Numbered and bare.
`

func TestReadFactsListsWorkaroundsAndNamesFactsWithoutProvenance(t *testing.T) {
	files := fstest.MapFS{
		"repos/github.com/example-org/shop-web/seed-data/SKILL.md": {Data: []byte(seedSkill)},
		"repos/github.com/example-org/shop-web/setup":              {Data: []byte("- not markdown\n")},
		"skills/review/SKILL.md":                                   {Data: []byte("- a team skill is not a repository fact\n")},
	}
	got, err := ReadFacts(files, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := "repos/github.com/example-org/shop-web/seed-data/SKILL.md"
	want := Facts{
		Workarounds: []Fact{{File: file, Line: 8, Issue: "https://github.com/example-org/moor/issues/7"}},
		Problems: []FactProblem{
			{file, "Facts on lines 9, 15 say neither where they came from nor what kind they are: add from: task/<id> and kind: repo, or kind: workaround <issue URL>."},
			{file, "Workarounds on line 10 name no issue: add the URL of the issue whose fix ends each one."},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadFactsOfAHomeWithNoRepositoryFoldersFindsNothing(t *testing.T) {
	got, err := ReadFacts(fstest.MapFS{"tasks/a.yaml": {Data: []byte("name: a\n")}}, nil)
	if err != nil || len(got.Workarounds) != 0 || len(got.Problems) != 0 {
		t.Fatalf("got %+v, %v; want nothing", got, err)
	}
}

func TestReadFactsFlagsOnlyLinesAddedOrChangedSinceBeforeButListsEveryWorkaround(t *testing.T) {
	file := "repos/github.com/example-org/shop-web/seed-data/SKILL.md"
	before := fstest.MapFS{file: {Data: []byte(seedSkill)}}
	now := strings.Replace(seedSkill, "- Nobody said where this one came from.\n", "- Nobody said where this one came from.\n- A new fact, also bare.\n", 1)
	now = strings.Replace(now, "1. Numbered and bare.", "1. Numbered, bare and edited.", 1)
	got, err := ReadFacts(fstest.MapFS{file: {Data: []byte(now)}}, before)
	if err != nil {
		t.Fatal(err)
	}
	want := Facts{
		Workarounds: []Fact{{File: file, Line: 8, Issue: "https://github.com/example-org/moor/issues/7"}},
		Problems:    []FactProblem{{file, "Facts on lines 10, 16 say neither where they came from nor what kind they are: add from: task/<id> and kind: repo, or kind: workaround <issue URL>."}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestLinesNamesTheFirstFewAndCountsTheRest(t *testing.T) {
	if got := lines([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}); got != "lines 1, 2, 3, 4, 5, 6, 7, 8 and 2 more" {
		t.Fatalf("got %q", got)
	}
}

func TestReadFactsHoldsATeamNotesLineToTheSameProvenanceAsASkillsFact(t *testing.T) {
	file := "repos/github.com/example-org/shop-web/" + NotesFile
	got, err := ReadFacts(fstest.MapFS{file: {Data: []byte("# Team notes\n\n- Subjects read [WP-n] area: what. <!-- from: task/41, kind: repo -->\n- Never bump hylid-bridge.\n")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []FactProblem{{file, "Facts on line 4 say neither where they came from nor what kind they are: add from: task/<id> and kind: repo, or kind: workaround <issue URL>."}}
	if !reflect.DeepEqual(got.Problems, want) {
		t.Fatalf("problems %+v, want %+v", got.Problems, want)
	}
}
