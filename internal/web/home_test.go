package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestHomeGreetsByTheFirstWordOfTheAccountName(t *testing.T) {
	for name, tc := range map[string]struct {
		p    page
		want string
	}{
		"full name":  {page{Person: "mia", Name: "Mia Chen"}, "mia"},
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

func TestHomeChipMetaNamesTheFirstRepositoryAndHowManyMore(t *testing.T) {
	repo := func(p string) domain.Repo { return domain.Repo{Host: "github.com", Path: domain.RepoPath(p)} }
	for name, tc := range map[string]struct {
		repos []domain.Repo
		want  string
	}{
		"none": {nil, "saved task · any repository"},
		"one":  {[]domain.Repo{repo("o/moor")}, "saved task · moor"},
		"nine": {[]domain.Repo{repo("o/moor-pilot-example"), repo("o/moor"), repo("o/a"), repo("o/b"), repo("o/c"), repo("o/d"), repo("o/e"), repo("o/f"), repo("o/g")}, "saved task · moor-pilot-example +8"},
	} {
		chips, _ := homeChipsOf([]specEntry{{File: "tasks/s.yaml", Name: "S", Spec: domain.TaskSpec{Repositories: tc.repos}}}, nil)
		if len(chips) != 1 || chips[0].Meta != tc.want {
			t.Errorf("%s: chips %+v, want one with meta %q", name, chips, tc.want)
		}
	}
}

func TestHomeChipAlwaysHasATitle(t *testing.T) {
	for name, tc := range map[string]struct{ name, want string }{
		"named":      {"CVE sweep", "CVE sweep"},
		"empty":      {"", "cve-sweep"},
		"whitespace": {"  ", "cve-sweep"},
	} {
		chips, _ := homeChipsOf([]specEntry{{File: "tasks/cve-sweep.yaml", Name: tc.name}}, nil)
		if len(chips) != 1 || chips[0].Label != tc.want {
			t.Errorf("%s: chips %+v, want the title %q", name, chips, tc.want)
		}
	}
}

func TestHomeSortsRowsIntoWhatNeedsThePersonAndWhatIsWorking(t *testing.T) {
	rows := []rowView{
		{ID: "6", Group: domain.GroupDone},
		{ID: "5", Group: groupWaiting, Wait: waitShort[domain.WaitPerson]},
		{ID: "4", Group: domain.GroupRunning},
		{ID: "3", Group: domain.GroupQueued, Wait: "waits for a slot"},
		{ID: "2", Group: domain.GroupFailed},
		{ID: "1", Group: domain.GroupRunning},
	}
	needs, working := nowOf(rows)
	ids := func(rs []rowView) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(needs); got != "5" {
		t.Errorf("needs = %s, want 5", got)
	}
	if got := ids(working); got != "4,3,1" {
		t.Errorf("working = %s, want 4,3,1 in the order given", got)
	}
}

func TestTheTopBarNeedsCountAndTheListHeadsEqualTheLengthsOfTheLists(t *testing.T) {
	var rows []rowView
	for i := 9; i >= 1; i-- {
		id := fmt.Sprint(i)
		r := rowView{ID: id, Href: "/tasks/" + id, Title: "Task " + id, Group: domain.GroupRunning}
		if i > 2 {
			r.Group, r.Wait = groupWaiting, waitShort[domain.WaitPerson]
		}
		rows = append(rows, r)
	}
	v := homeView{Hello: "Mia"}
	v.Needs, v.Working = nowOf(rows)
	if len(v.Needs) != 7 || len(v.Working) != 2 {
		t.Fatalf("got %d needing and %d working, want 7 and 2", len(v.Needs), len(v.Working))
	}
	bar, list := renderText(t, homeEnd(v)), renderText(t, homeNow(v))
	hasAll(t, bar, needsText(len(v.Needs)))
	if strings.Contains(bar, "working") {
		t.Errorf("the bar repeats the Working list head: %s", bar)
	}
	hasAll(t, list,
		`<span>Needs you</span> <span class="mo-group-count">7</span>`,
		`<span>Working</span> <span class="mo-group-count">2</span>`,
		"2 more in Tasks", `href="/tasks?group=state"`)
	if got := strings.Count(list, "mo-now-row"); got != nowEach+2 {
		t.Errorf("drew %d rows, want %d needing (at most) and 2 working", got, nowEach+2)
	}
}

func TestHomeDrawsNoListWithNoRows(t *testing.T) {
	v := homeView{Needs: []rowView{{ID: "1", Href: "/tasks/1", Title: "Ask"}}}
	list := renderText(t, homeNow(v))
	if !strings.Contains(list, "Needs you") || strings.Contains(list, "Working") {
		t.Error("want the Needs you list alone")
	}
	if strings.Contains(renderText(t, homeEnd(v)), "working") {
		t.Error("the bar counts working with nothing working")
	}
}

func TestTheTopBarCountsTheTasksThatNeedThePerson(t *testing.T) {
	for n, want := range map[int]string{1: "1 task needs you", 3: "3 tasks need you"} {
		if got := needsText(n); got != want {
			t.Errorf("needsText(%d) = %q, want %q", n, got, want)
		}
	}
}
