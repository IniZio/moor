package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

func TestAnOutcomeIsDrawnAsTheReportDrawsIt(t *testing.T) {
	for o, want := range map[domain.Outcome]string{
		domain.OutcomePass: "done", domain.OutcomeFail: "failed", domain.OutcomeLook: "look", domain.OutcomeBlocked: "needs", domain.OutcomeSkip: "skip",
	} {
		if got := outcomeGlyph(o); got != want {
			t.Errorf("glyph of %s = %q, want %q", o, got, want)
		}
	}
	if outcomeGlyph("") != "done" || outcomeTone(domain.OutcomePass) != "" || outcomeTone(domain.OutcomeBlocked) != "wait" || outcomeTone(domain.OutcomeFail) != "bad" {
		t.Errorf("a pass is quiet, a blocked row waits on a person and a fail is bad")
	}
}

func pullRun(id string, group string, subject string, ago time.Duration, rows ...domain.CaseRow) runInput {
	t := domain.Task{ID: domain.TaskID(id), State: domain.Done, Repo: domain.Repo{Host: "github.com", Path: "example-org/school-web"}, CreatedAt: sunday.Add(-ago), EndedAt: sunday.Add(-ago + 6*time.Minute), Commit: "c2e81b4aa0"}
	t.Event = &domain.Event{Source: "github", Group: domain.EventGroup(group)}
	if subject == "" {
		t.Event = nil
	}
	return runInput{Task: t, Rows: rows, Text: domain.EventText{Subject: subject, Title: "Late submissions show a banner"}}
}

func row(id, word string, o domain.Outcome) domain.CaseRow {
	return domain.CaseRow{Case: id, Result: word, Outcome: o, Group: "Expected results"}
}

func TestRunsGroupUnderTheirPullRequestNewestFirstAndCountTheirChecks(t *testing.T) {
	words := domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Regression", Outcome: domain.OutcomeFail}}
	in := []runInput{
		pullRun("30", "o/r#57", "pull request #57", 2*time.Hour, row("A", "Pass", domain.OutcomePass), row("B", "Pass", domain.OutcomePass), row("C", "Pass", domain.OutcomePass)),
		pullRun("29", "o/r#54", "pull request #54", 30*time.Hour, row("A", "Pass", domain.OutcomePass)),
		pullRun("28", "o/r#57", "pull request #57", 50*time.Hour, row("A", "Regression", domain.OutcomeFail), row("B", "Pass", domain.OutcomePass)),
	}
	groups, width := groupRuns(in, words, sunday)
	if len(groups) != 2 || groups[0].Label != "#57" || groups[1].Label != "#54" {
		t.Fatalf("groups %+v, want #57 then #54", groups)
	}
	if groups[0].Title != "Late submissions show a banner" || groups[0].Repo != "example-org/school-web" {
		t.Errorf("group head %q in %q", groups[0].Title, groups[0].Repo)
	}
	runs := groups[0].Runs
	if len(runs) != 2 || runs[0].Label != "2nd check" || runs[1].Label != "1st check" || !runs[0].Current || runs[1].Current || groups[1].Runs[0].Current {
		t.Errorf("runs %+v: want the newest first as 2nd check, current only there", runs)
	}
	if width != 3 {
		t.Errorf("width %d, want the 3 cases of the widest group", width)
	}
	checkRunRows(t, runs)
}

func checkRunRows(t *testing.T, runs []runRow) {
	t.Helper()
	if runs[0].Line != "3 Pass" || runs[1].Line != "1 Regression · 1 Pass" || runs[0].Commit != "c2e81b4" || runs[0].Age != "2h" || runs[0].Took != "6m 00s" {
		t.Errorf("run rows %+v", runs)
	}
	// The older check has no case C: a gap in the strip, where the newer has a pass.
	old := runs[1].Strip
	if len(old) != 3 || old[0].Glyph != "failed" || old[0].Tone != "bad" || old[1].Glyph != "done" || !old[2].Gap {
		t.Errorf("older strip %+v", old)
	}
	if runs[0].Href != "/tasks/30" {
		t.Errorf("href %q", runs[0].Href)
	}
}

func TestRunsWithNoPullRequestSitUnderTheirRepositoryLabelledByDate(t *testing.T) {
	other := pullRun("3", "", "", 27*time.Hour)
	other.Task.Repo.Path = "example-org/school-api"
	in := []runInput{pullRun("5", "", "", 26*time.Hour), other, pullRun("4", "", "", 8*24*time.Hour)}
	groups, width := groupRuns(in, nil, sunday)
	if len(groups) != 2 || groups[0].Label != "" || groups[0].Repo != "example-org/school-web" || len(groups[0].Runs) != 2 || groups[1].Repo != "example-org/school-api" || width != 0 {
		t.Fatalf("groups %+v width %d, want one plain group a repository", groups, width)
	}
	if got := groups[0].Runs[0].Label; got != "5 Dec 09:40" {
		t.Errorf("label %q, want the day and time it ran", got)
	}
}

func TestARunThatIsStillGoingSaysItsStateInWords(t *testing.T) {
	for state, want := range map[domain.State]string{domain.Running: "Working", domain.Waiting: "Waiting"} {
		r := pullRun("8", "", "", time.Hour)
		r.Task.State, r.Task.EndedAt = state, time.Time{}
		groups, _ := groupRuns([]runInput{r}, nil, sunday)
		if row := groups[0].Runs[0]; row.Line != want || row.Took != "" {
			t.Errorf("%s: row %+v, want line %q", state, row, want)
		}
	}
}

func TestTheAsideIsLeftOutWhenItHasNothingToShow(t *testing.T) {
	running := domain.Task{ID: "13", State: domain.Running, Spec: &domain.Spec{Name: "Checks"}, Repo: domain.Repo{Host: "github.com", Path: "example-org/school-web"}, CreatedAt: sunday.Add(-time.Hour)}
	body := asMia(savedPageRig(t, runsOfSpec{tasks: []domain.Task{running}}), http.MethodGet, "/saved/checks", nil).Body.String()
	hasAll(t, body, ">Working<", "example-org/")
	if strings.Contains(body, "mo-sv-aside") || strings.Contains(body, "Typical run") {
		t.Errorf("an aside with nothing in it is drawn: %s", body)
	}
}

func TestARunThatFailedWithNoReportSaysWhyAndKeepsItsStateGlyph(t *testing.T) {
	r := pullRun("9", "", "", time.Hour)
	r.Task.State, r.Task.Failure = domain.Failed, "No tag after v2.3.0.\ngit describe exited 128"
	groups, _ := groupRuns([]runInput{r}, nil, sunday)
	if row := groups[0].Runs[0]; row.Line != "No tag after v2.3.0." || row.Glyph != "failed" || len(row.Strip) != 0 {
		t.Errorf("row %+v", row)
	}
}

func TestCasesAcrossChecksReadTheNewestReportsFirstTableAndCountTheOthers(t *testing.T) {
	words := domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Regression", Outcome: domain.OutcomeFail}}
	reg := func(id, word string, o domain.Outcome) domain.CaseRow {
		return domain.CaseRow{Case: id, Result: word, Outcome: o, Group: "Regression tests"}
	}
	in := []runInput{
		pullRun("2", "o/r#1", "pull request #1", time.Hour, row("A", "Pass", domain.OutcomePass), reg("R1", "Pass", domain.OutcomePass), reg("R2", "Regression", domain.OutcomeFail)),
		pullRun("1", "o/r#1", "pull request #1", 3*time.Hour, row("A", "Regression", domain.OutcomeFail)),
	}
	groups, _ := groupRuns(in, words, sunday)
	grid := acrossChecks(groups[0], words)
	if grid.Heading != "Expected results" || !slices.Equal(grid.Checks, []string{"1st", "2nd"}) || len(grid.Rows) != 1 {
		t.Fatalf("grid %+v", grid)
	}
	a := grid.Rows[0]
	if a.Case != "A" || a.Word != "Pass" || a.Marks[0].Glyph != "failed" || a.Marks[1].Glyph != "done" {
		t.Errorf("row %+v", a)
	}
	if len(grid.Others) != 1 || grid.Others[0] != (tableCount{"Regression tests", "1 Regression · 1 Pass"}) {
		t.Errorf("others %+v", grid.Others)
	}
}

func TestTheShortWordsOfWhenASavedTaskStarts(t *testing.T) {
	s := &server{}
	for cron, want := range map[string]string{"0 9 * * 1": "Mon 09:00", "30 6 * * *": "Daily 06:30", "0 9 * * 1-5": "Weekdays 09:00", "0 9 * * 1,3": "Mon, Wed 09:00", "0 9 1 * *": "On the schedule 0 9 1 * *"} {
		if got := s.shortSchedule(domain.ScheduleOn{Cron: cron}); got != want {
			t.Errorf("%q = %q, want %q", cron, got, want)
		}
	}
	if got := s.startsShort(domain.TaskSpec{On: domain.On{PullRequest: &domain.PullRequestOn{}}}); got != (startsView{"pr", "pull request", "pull requests"}) {
		t.Errorf("pull request: %+v", got)
	}
	if got := s.startsShort(domain.TaskSpec{On: domain.On{Schedule: []domain.ScheduleOn{{Cron: "0 9 * * 1"}}}}); got != (startsView{"clock", "schedule", "Mon 09:00"}) {
		t.Errorf("schedule: %+v", got)
	}
	if got := s.startsShort(domain.TaskSpec{}); got != (startsView{"hand", "by hand", "by hand"}) {
		t.Errorf("by hand: %+v", got)
	}
}

func TestALastRunDrawsHowItCameOutAndSaysItInTheTasksWords(t *testing.T) {
	task := func(st domain.State) domain.Task {
		return domain.Task{ID: "7", State: st, CreatedAt: sunday.Add(-3 * time.Hour), Failure: "Out of disk.\nmore"}
	}
	gist := domain.ResultGist{Line: "an agent line", Counts: "1 Regression · 12 Pass", Worst: domain.OutcomeFail}
	for name, tc := range map[string]struct {
		l    domain.TaskListing
		ask  string
		want lastRun
	}{
		"a report with a fail": {domain.TaskListing{Task: task(domain.Done), Result: gist}, "", lastRun{"failed", "Failed", "bad", "1 Regression · 12 Pass", "3h", "/tasks/7"}},
		"a report all passed":  {domain.TaskListing{Task: task(domain.Done), Result: domain.ResultGist{Counts: "13 Pass", Worst: domain.OutcomePass}}, "", lastRun{"done", "Done", "", "13 Pass", "3h", "/tasks/7"}},
		"a blocked row":        {domain.TaskListing{Task: task(domain.Done), Result: domain.ResultGist{Counts: "1 Blocked · 2 Pass", Worst: domain.OutcomeBlocked}}, "", lastRun{"needs", "Blocked", "wait", "1 Blocked · 2 Pass", "3h", "/tasks/7"}},
		"a look":               {domain.TaskListing{Task: task(domain.Done), Result: domain.ResultGist{Counts: "1 Looks off", Worst: domain.OutcomeLook}}, "", lastRun{"look", "Looks off", "wait", "1 Looks off", "3h", "/tasks/7"}},
		"a report with no row": {domain.TaskListing{Task: task(domain.Done), Result: domain.ResultGist{Line: "Upgraded 4 packages"}}, "", lastRun{"done", "Done", "", "Upgraded 4 packages", "3h", "/tasks/7"}},
		"asking":               {domain.TaskListing{Task: task(domain.Waiting), Result: gist}, "Should a major bump go in?", lastRun{"needs", "Needs you", "wait", "Should a major bump go in?", "3h", "/tasks/7"}},
		"failed":               {domain.TaskListing{Task: task(domain.Failed)}, "", lastRun{"failed", "Failed", "bad", "Out of disk.", "3h", "/tasks/7"}},
		"working":              {domain.TaskListing{Task: task(domain.Running)}, "", lastRun{"working", "Working", "", "Working", "3h", "/tasks/7"}},
	} {
		if got := lastRunOf(tc.l, tc.ask, sunday); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestShortAgesAndOrdinals(t *testing.T) {
	for d, want := range map[time.Duration]string{20 * time.Second: "now", 12 * time.Minute: "12m", 28 * time.Hour: "28h", 72 * time.Hour: "3d", 11 * 24 * time.Hour: "11d"} {
		if got := shortAgo(sunday, sunday.Add(-d)); got != want {
			t.Errorf("%v = %q, want %q", d, got, want)
		}
	}
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 21: "21st", 112: "112th"} {
		if got := ordinal(n); got != want {
			t.Errorf("%d = %q, want %q", n, got, want)
		}
	}
}

func TestTheTypicalRunIsTheMedianOfTheRunsThatEnded(t *testing.T) {
	span := func(d time.Duration) domain.Task { return domain.Task{CreatedAt: sunday, EndedAt: sunday.Add(d)} }
	got, n := typicalTook([]domain.Task{span(5 * time.Minute), span(9 * time.Minute), span(7 * time.Minute), {CreatedAt: sunday}})
	if got != "7m 00s" || n != 3 {
		t.Errorf("median %q of %d, want 7m 00s of 3", got, n)
	}
	if got, n := typicalTook(nil); got != "" || n != 0 {
		t.Errorf("none: %q %d", got, n)
	}
}

// runsOfSpec lists the tasks of one saved task, newest first, with the report each published.
type runsOfSpec struct {
	linkTasks
	tasks     []domain.Task
	summaries map[domain.TaskID]string
}

func (r runsOfSpec) ListTasks(_ context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	var items []domain.TaskListing
	for _, t := range r.tasks {
		if t.Spec != nil && t.Spec.Name == f.Spec && len(items) < f.Limit {
			items = append(items, domain.TaskListing{Task: t, Page: 1, Result: domain.ResultGist{Counts: "1 Fail · 1 Pass", Worst: domain.OutcomeFail}})
		}
	}
	return domain.TaskList{Items: items, Total: len(r.tasks)}, nil
}

func (r runsOfSpec) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	return []domain.ResultVersion{{Task: id, N: 1, Line: "a line", Summary: r.summaries[id]}}, nil
}

func savedPageRig(t *testing.T, tasks TaskReader) http.Handler {
	t.Helper()
	table := newTable()
	h := newTaskRig(t, table)
	if w := asMia(h, http.MethodPut, "/api/task-specs/checks", url.Values{"form": {"1"}, "base": {"0"}, "name": {"Checks"}, "prompt": {"Read the ticket first."}}); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	deps := savedTaskDeps()
	deps.Machines = noMachines{}
	deps.TaskSpecs = taskspec.New(table, namedParser{}, fixedClock{})
	deps.SpecForms = namedParser{}
	deps.Specs = tableSpecs{table}
	deps.Tasks = tasks
	srv, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestASavedTaskThatNeverRanSaysSoAndShowsItsPromptAndFacts(t *testing.T) {
	h := savedPageRig(t, linkTasks{})
	w := asMia(h, http.MethodGet, "/saved/checks", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%d", w.Code)
	}
	hasAll(t, w.Body.String(), ">Checks</h1>", ">v1</span>", "No runs yet. It starts by hand.", "Read the ticket first.", `aria-label="Stored prompt"`, "Saved by", `href="/task-specs/checks"`,
		`aria-selected="true"`, ">Runs<span class=\"os-tabs-count\">0<", ">Versions<span class=\"os-tabs-count\">1<")
	if strings.Contains(w.Body.String(), "Cases across checks") {
		t.Errorf("a saved task that never ran draws the cases across its checks")
	}
	if w := asMia(h, http.MethodGet, "/saved/nothing-here", nil); w.Code != http.StatusNotFound {
		t.Errorf("a saved task that is not saved: %d, want 404", w.Code)
	}
}

func TestASavedTasksRunsShowTheirCasesAndTheAsideAcrossChecks(t *testing.T) {
	ran := func(id string, ago time.Duration) domain.Task {
		return domain.Task{ID: domain.TaskID(id), State: domain.Done, Spec: &domain.Spec{Name: "Checks"}, CreatedAt: sunday.Add(-ago), EndedAt: sunday.Add(-ago + 5*time.Minute)}
	}
	h := savedPageRig(t, runsOfSpec{
		tasks:     []domain.Task{ran("12", time.Hour), ran("11", 5*time.Hour)},
		summaries: map[domain.TaskID]string{"12": "| Case | Result |\n|---|---|\n| A | Pass |\n| B | Fail |\n", "11": "| Case | Result |\n|---|---|\n| A | Fail |\n"},
	})
	body := asMia(h, http.MethodGet, "/saved/checks", nil).Body.String()
	hasAll(t, body, ">Runs<span class=\"os-tabs-count\">2<", ">1 Fail · 1 Pass<", ">1 Fail<", `href="/tasks/12"`, `aria-current="true"`, ">current<", "Cases across checks", ">Typical run<", "median of 2", `title="B: not in this check"`)
	if v := asMia(h, http.MethodGet, "/saved/checks?tab=versions", nil).Body.String(); !strings.Contains(v, "1 versions") || strings.Contains(v, "Cases across checks") {
		t.Errorf("the Versions tab: %s", v)
	}
	if p := asMia(h, http.MethodGet, "/saved/checks?tab=prompt&run=1", nil).Body.String(); !strings.Contains(p, "Read the ticket first.") {
		t.Errorf("the Prompt tab lacks the prompt")
	}
}

func TestRunsOnNamesTheFirstRepositoryAndHowManyMore(t *testing.T) {
	repo := func(n string) domain.Repo {
		return domain.Repo{Host: "github.com", Path: domain.RepoPath("example-org/" + n)}
	}
	cases := []struct {
		repos       []domain.Repo
		short, full string
	}{
		{nil, "any repository", "any repository"},
		{[]domain.Repo{repo("shop-web")}, "shop-web", "example-org/shop-web"},
		{[]domain.Repo{repo("shop-web"), repo("shop-api")}, "shop-web +1", "example-org/shop-web, example-org/shop-api"},
		{[]domain.Repo{repo("shop-web"), repo("a"), repo("b"), repo("c"), repo("d"), repo("e"), repo("f"), repo("g")}, "shop-web +7", "example-org/shop-web, example-org/a, example-org/b, example-org/c, example-org/d, example-org/e, example-org/f, example-org/g"},
	}
	for _, c := range cases {
		if short, full := repoNames(c.repos); short != c.short || full != c.full {
			t.Errorf("repoNames = %q, %q; want %q, %q", short, full, c.short, c.full)
		}
	}
}

func TestANextStartIsWrittenLikeStartsInTheSchedulesZoneAndNamesTheZoneOnlyWhenItIsNotTheViewers(t *testing.T) {
	at := time.Date(2026, time.December, 20, 22, 0, 0, 0, time.UTC)
	for _, c := range []struct{ zone, want string }{
		{"", "Mon 21 Dec 09:00"},
		{"UTC", "Sun 20 Dec 22:00"},
		{"Asia/Hong_Kong", "Mon 21 Dec 06:00 HKT"},
		{"Nowhere/Land", "Sun 20 Dec 22:00"},
	} {
		next := at
		if c.zone == "" {
			next = time.Date(2026, time.December, 21, 9, 0, 0, 0, time.UTC)
			c.want = "Mon 21 Dec 09:00"
		}
		if got := nextText(next, c.zone); got != c.want {
			t.Errorf("zone %q: %q, want %q", c.zone, got, c.want)
		}
	}
}

func TestAccessIsSaidInWordsForAnyMethodsAndPaths(t *testing.T) {
	get := []domain.Method{"GET", "HEAD"}
	for _, c := range []struct {
		allow []domain.Entry
		want  string
	}{
		{nil, "read"},
		{[]domain.Entry{{Methods: get, Path: "/**"}}, "GET and HEAD, any path"},
		{[]domain.Entry{{Methods: []domain.Method{"GET"}, Path: "/repos/{repo}/pulls"}}, "GET, /repos/{repo}/pulls"},
		{[]domain.Entry{{Methods: []domain.Method{"GET", "POST", "PUT"}, Path: "/api/**"}}, "GET, POST and PUT, under /api"},
		{[]domain.Entry{{Path: "/**"}}, "any method, any path"},
		{[]domain.Entry{{Methods: get, Path: "/a/**"}, {Methods: []domain.Method{"POST"}, Path: "/b"}}, "GET and HEAD, under /a; POST, /b"},
	} {
		if got := hostWhat(c.allow); got != c.want {
			t.Errorf("%+v = %q, want %q", c.allow, got, c.want)
		}
	}
}

func TestTheAgentIsNamedWhenTheDefaultResolvesAndOtherwiseSaysItIsTheDefault(t *testing.T) {
	if name, def := agentName("grok", "claude", true); name != "grok" || def {
		t.Errorf("own agent: %q default %v", name, def)
	}
	if name, def := agentName("", "claude", true); name != "claude" || !def {
		t.Errorf("default known: %q default %v", name, def)
	}
	if name, def := agentName("", "", false); name != "the default agent" || def {
		t.Errorf("default unknown: %q default %v", name, def)
	}
}
