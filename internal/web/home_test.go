package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestHomeGreetsByTheFirstWordOfTheAccountName(t *testing.T) {
	for name, tc := range map[string]struct {
		p    page
		want string
	}{
		"full name":  {page{Person: "mia", Name: "Mia Chen"}, "Mia"},
		"login only": {page{Person: "mia", Name: "mia"}, "mia"},
		"no name":    {page{Person: "mia"}, "mia"},
	} {
		if got := firstName(tc.p); got != tc.want {
			t.Errorf("%s: greeted %q, want %q", name, got, tc.want)
		}
	}
}

func TestHomeOffersTwoSavedTasksAndTwoResultPagesInOrder(t *testing.T) {
	specs := []specEntry{
		{File: "tasks/a.yaml", Name: "A", Spec: domain.TaskSpec{Repositories: []domain.Repo{{Host: "github.com", Path: "o/shop-web"}}}},
		{File: "tasks/broken.yaml", Problem: "bad"},
		{File: "tasks/b.yaml", Name: "B"},
		{File: "tasks/c.yaml", Name: "C"},
	}
	rows := []rowView{
		{ID: "9", Href: "/tasks/9", Title: "No page", Age: "1m ago"},
		{ID: "8", Href: "/tasks/8", Title: "Newest", Age: "2m ago", Page: 1},
		{ID: "7", Href: "/tasks/7", Title: "Next", Age: "3h ago", Page: 2},
		{ID: "6", Href: "/tasks/6", Title: "Third", Age: "4h ago", Page: 1},
	}
	chips, saved := homeChipsOf(specs, rows)
	want := []homeChip{
		{Label: "A", Meta: "saved task · shop-web", Href: "/task-specs/a"},
		{Label: "B", Meta: "saved task · any repository", Href: "/task-specs/b"},
		{Label: "Newest", Meta: "result page · 2m ago", Href: "/tasks/8/result", Result: true},
		{Label: "Next", Meta: "result page · 3h ago", Href: "/tasks/7/result", Result: true},
	}
	if saved != 3 || len(chips) != len(want) {
		t.Fatalf("got %d saved and chips %+v, want 3 saved and %+v", saved, chips, want)
	}
	for i := range want {
		if chips[i] != want[i] {
			t.Errorf("chip %d = %+v, want %+v", i, chips[i], want[i])
		}
	}
}

func TestTheTopBarCountsTheTasksThatNeedThePerson(t *testing.T) {
	for n, want := range map[int]string{1: "1 task needs you", 3: "3 tasks need you"} {
		if got := needsText(n); got != want {
			t.Errorf("needsText(%d) = %q, want %q", n, got, want)
		}
	}
}
