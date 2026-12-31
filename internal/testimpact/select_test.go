package testimpact

import (
	"reflect"
	"testing"
)

// fixture is a map of one file with two functions of two regions each, one declaration that a function mentions, and four tests.
//
//	a.go lines  1-10 func One (regions 1-4, 5-10)    lines 12-22 func Two (region 12-20)
//	a.go line 24 decl limit, mentioned by Two on line 15 and by TestMention
func fixture() *Map {
	m := &Map{Format: Format, Files: []string{"a.go", "b.go"}, Names: []string{"limit", WalkName}, Lits: []string{"testdata"}}
	for _, r := range [][2]int{{1, 4}, {5, 10}, {12, 20}} {
		m.Regions.File = append(m.Regions.File, 0)
		m.Regions.Start = append(m.Regions.Start, r[0])
		m.Regions.End = append(m.Regions.End, r[1])
	}
	m.Scopes = []Scope{
		{File: 0, Kind: "func", Key: "One", Start: 1, End: 10},
		{File: 0, Kind: "func", Key: "Two", Start: 12, End: 22, Uses: []int{0, 15}},
		{File: 0, Kind: "decl", Key: "var:limit", Start: 24, End: 24, Declares: []int{0}, Propagate: true},
		{File: 0, Kind: "test", Key: "TestMention", Test: "TestMention", Start: 30, End: 40, Uses: []int{0, 31}},
		{File: 0, Kind: "test", Key: "TestReads", Test: "TestReads", Start: 42, End: 50, LitUses: []int{0, 43}},
	}
	add := func(name, status string, ran ...int) {
		m.Tests = append(m.Tests, Test{Name: name, Status: status, Cover: NewCover(m.Regions.Len(), ran)})
	}
	add("TestFirstHalf", StatusPass, 0)
	add("TestSecondHalf", StatusPass, 1)
	add("TestTwo", StatusPass, 2)
	add("TestMention", StatusPass, 0)
	add("TestReads", StatusPass)
	return m
}

func names(s Selection) []string {
	if len(s.Run) == 0 {
		return nil
	}
	return s.Run
}

func TestAChangedLineSelectsOnlyTheTestsThatRanIt(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Spans: []Span{{File: "a.go", Start: 6, End: 6}}}, Options{})
	if want := []string{"TestSecondHalf"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", got.Run, want)
	}
}

func TestByScopeSelectsEveryTestThatRanAnyPartOfTheFunction(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Spans: []Span{{File: "a.go", Start: 6, End: 6}}}, Options{ByScope: true})
	if want := []string{"TestFirstHalf", "TestMention", "TestSecondHalf"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", got.Run, want)
	}
}

func TestALineInAFunctionButOutsideItsRegionsSelectsTheTestsThatRanTheFunction(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Spans: []Span{{File: "a.go", Start: 21, End: 21}}}, Options{})
	if want := []string{"TestTwo"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", got.Run, want)
	}
}

func TestALineInNoScopeSelectsEverything(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Spans: []Span{{File: "a.go", Start: 11, End: 11}}}, Options{})
	if !got.All || got.Reason == "" {
		t.Fatalf("got %+v", got)
	}
}

func TestAChangedNameSelectsTheTestsThatRanTheLineThatMentionsIt(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Names: []string{"limit"}}, Options{})
	if want := []string{"TestMention", "TestTwo"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", got.Run, want)
	}
}

func TestAChangedFileSelectsTheTestsWhoseCodeSpellsItsPath(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Paths: []string{"pkg/testdata/in.json"}}, Options{})
	if want := []string{"TestReads"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", got.Run, want)
	}
}

func TestAChangeTheClassifierCannotTraceSelectsEverything(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{All: "go.mod changed"}, Options{})
	if !got.All || got.Reason != "go.mod changed" || got.Count() != 5 {
		t.Fatalf("got %+v", got)
	}
}

func TestAFileTheMapHasNoEntryForSelectsEverything(t *testing.T) {
	t.Parallel()
	got := fixture().Select(Change{Spans: []Span{{File: "zzz.go", Start: 1, End: 1}}}, Options{})
	if !got.All {
		t.Fatalf("got %+v", got)
	}
}

func TestANewTestAndATestThatDidNotPassAreAlwaysSelected(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Tests[1].Status = StatusSkip
	got := m.Select(Change{Tests: []string{"TestBrandNew"}}, Options{})
	want := []string{"TestBrandNew", "TestSecondHalf"}
	if !reflect.DeepEqual(names(got), want) || got.New != 1 || got.Unproven != 1 {
		t.Fatalf("got %+v, want %v", got, want)
	}
}

func TestNothingChangedSelectsNothing(t *testing.T) {
	t.Parallel()
	if got := fixture().Select(Change{}, Options{}); len(got.Run) != 0 || got.All {
		t.Fatalf("got %+v", got)
	}
}
