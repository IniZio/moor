package web

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// The saved task pages draw an outcome as the report does: a quiet check for pass, a red cross for fail, an eye for a
// look, an exclamation mark for blocked and a dash for a skip.
func outcomeGlyph(o domain.Outcome) string {
	switch o {
	case domain.OutcomeFail:
		return "failed"
	case domain.OutcomeLook:
		return "look"
	case domain.OutcomeBlocked:
		return "needs"
	case domain.OutcomeSkip:
		return "skip"
	case domain.OutcomePass:
		return "done"
	}
	return "done"
}

// outcomeTone colours a glyph or a word: bad for a fail, wait for what a person must look at, flat for a skip, and none
// for a pass, which stays quiet.
func outcomeTone(o domain.Outcome) string {
	switch o {
	case domain.OutcomeFail:
		return "bad"
	case domain.OutcomeLook, domain.OutcomeBlocked:
		return "wait"
	case domain.OutcomeSkip:
		return "flat"
	case domain.OutcomePass:
		return ""
	}
	return ""
}

// markView is one case's result at a glance. Gap says the case is not in that check.
type markView struct {
	Case, Word, Glyph, Tone string
	Gap                     bool
}

func markOf(r domain.CaseRow) markView {
	return markView{Case: r.Case, Word: r.Result, Glyph: outcomeGlyph(r.Outcome), Tone: outcomeTone(r.Outcome)}
}

// runRow is one run of a saved task: the check it was on a pull request, the commit, a mark for each case, the counts in
// the task's words and how long it took.
type runRow struct {
	Label, Commit, Line, Took, Age, Href string
	Strip                                []markView
	// Glyph and Tone draw the run's own state when it published no case row.
	Glyph, Tone string
	Current     bool
}

// runGroup is the runs on one pull request, or the runs with no pull request in one repository when Label is empty.
type runGroup struct {
	Label, Title, Repo, Href string
	Runs                     []runRow
	inputs                   []runInput
}

// runInput is a run as it was read: its task, the gist of its newest result and the case rows of that page.
type runInput struct {
	Task domain.Task
	Gist domain.ResultGist
	Rows []domain.CaseRow
	Text domain.EventText
}

// maxStrip bounds the marks a run row draws, so a long report keeps its row on one line.
const maxStrip = 24

// groupRuns puts runs, newest first, under the pull request each ran for, the groups in order of their newest run. In
// a group the runs stay newest first and count their checks from the oldest. The width is the most marks any run draws.
func groupRuns(in []runInput, words domain.ResultWords, now time.Time) (groups []runGroup, width int) {
	words = words.OrDefault()
	groups = bucketRuns(in)
	for gi := range groups {
		g := &groups[gi]
		first := g.inputs[0]
		if isPull(first) {
			g.Label, g.Title, g.Repo, g.Href = pullLabel(first.Text.Subject), first.Text.Title, string(first.Task.Repo.Path), first.Text.URL
		}
		ids := caseOrder(g.inputs)
		width = max(width, len(ids))
		for i, r := range g.inputs {
			row := runOf(r, words, now)
			row.Current = gi == 0 && i == 0
			row.Strip = stripOf(r.Rows, ids)
			if g.Label != "" {
				row.Label = ordinal(len(g.inputs)-i) + " check"
			} else {
				row.Label = r.Task.CreatedAt.UTC().Format("2 Jan 15:04")
			}
			g.Runs = append(g.Runs, row)
		}
	}
	return groups, width
}

// bucketRuns sorts runs into groups by the pull request each ran for, in the order of their first run.
func bucketRuns(in []runInput) []runGroup {
	var groups []runGroup
	at := map[string]int{}
	for _, r := range in {
		key := groupKey(r)
		if !isPull(r) {
			key = "repo " + string(r.Task.Repo.Path)
		}
		i, ok := at[key]
		if !ok {
			i = len(groups)
			at[key] = i
			groups = append(groups, runGroup{})
			if !isPull(r) {
				groups[i].Repo = string(r.Task.Repo.Path)
			}
		}
		groups[i].inputs = append(groups[i].inputs, r)
	}
	return groups
}

func groupKey(r runInput) string {
	if !isPull(r) {
		return ""
	}
	return string(r.Task.Event.Group)
}

// isPull says the run was started for a pull request.
func isPull(r runInput) bool {
	return r.Task.Event != nil && r.Text.Subject != "" && r.Task.Event.Group != ""
}

// pullLabel is "#57" for "pull request #57".
func pullLabel(subject string) string {
	if i := strings.LastIndex(subject, " "); i >= 0 {
		return subject[i+1:]
	}
	return subject
}

func runOf(r runInput, words domain.ResultWords, now time.Time) runRow {
	t := r.Task
	row := runRow{Commit: shortCommit(t.Commit), Href: "/tasks/" + string(t.ID), Age: shortAgo(now, t.CreatedAt)}
	row.Glyph = rowOf(domain.TaskListing{Task: t}, now, nil).glyph()
	if !t.EndedAt.IsZero() {
		row.Took = lasted(t.CreatedAt, t.EndedAt)
	}
	switch counts := domain.WordCounts(r.Rows, words); {
	case counts != "":
		row.Line = counts
	case t.State.Group() == domain.GroupFailed:
		row.Line = domain.FirstLine(t.Failure)
	default:
		row.Line = r.Gist.Line
	}
	if row.Line == "" {
		// A run that has not ended says its state; one that ended with nothing to report says nothing.
		switch {
		case t.State == domain.Waiting:
			row.Line = "Waiting"
		case t.State.Group() == domain.GroupRunning, t.State.Group() == domain.GroupQueued:
			row.Line = "Working"
		}
	}
	return row
}

func shortCommit(c domain.Commit) string {
	if len(c) > 7 {
		return string(c[:7])
	}
	return string(c)
}

// caseOrder lists the cases of runs, given newest first, in the order the oldest run that has each wrote it, at most
// maxStrip of them.
func caseOrder(runs []runInput) []string {
	var ids []string
	for _, r := range slices.Backward(runs) {
		for _, c := range r.Rows {
			if !slices.Contains(ids, c.Case) {
				ids = append(ids, c.Case)
			}
		}
	}
	return ids[:min(len(ids), maxStrip)]
}

// stripOf is a mark for each of ids, a gap for one the run has no row for.
func stripOf(rows []domain.CaseRow, ids []string) []markView {
	strip := make([]markView, len(ids))
	for i, id := range ids {
		strip[i] = markView{Case: id, Gap: true}
		if j := slices.IndexFunc(rows, func(c domain.CaseRow) bool { return c.Case == id }); j >= 0 {
			strip[i] = markOf(rows[j])
		}
	}
	return strip
}

// ordinal words n as 1st, 2nd, 3rd, 4th.
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

// shortAgo words the time since t in the fewest characters: now, 12m, 28h or 11d.
func shortAgo(now, t time.Time) string {
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// caseHistory is one case across the checks of a pull request: its mark in each, oldest first, and its newest word.
type caseHistory struct {
	Case  string
	Marks []markView
	Word  string
	Tone  string
}

// caseGrid is the "Cases across checks" aside for a group: the cases of its newest report's first table, and each other
// table of that report with its counts.
type caseGrid struct {
	Heading string
	Checks  []string
	Rows    []caseHistory
	Others  []tableCount
}

type tableCount struct{ Heading, Counts string }

// acrossChecks reads a group's runs, which are newest first, as one grid. It is empty when the group has no case row.
func acrossChecks(g runGroup, words domain.ResultWords) caseGrid {
	words = words.OrDefault()
	var newest []domain.CaseRow
	for _, r := range g.inputs {
		if len(r.Rows) > 0 {
			newest = r.Rows
			break
		}
	}
	if len(newest) == 0 {
		return caseGrid{}
	}
	grid := caseGrid{Heading: newest[0].Group}
	for i := range slices.Backward(g.inputs) {
		grid.Checks = append(grid.Checks, ordinal(len(g.inputs)-i))
	}
	order, byHeading := tablesOf(newest)
	for _, c := range byHeading[grid.Heading][:min(len(byHeading[grid.Heading]), 40)] {
		grid.Rows = append(grid.Rows, historyOf(c, g.inputs))
	}
	for _, heading := range order[1:] {
		grid.Others = append(grid.Others, tableCount{Heading: heading, Counts: domain.WordCounts(byHeading[heading], words)})
	}
	return grid
}

// tablesOf splits rows by the heading of the table each sits in, with the headings in the order they first appear.
func tablesOf(rows []domain.CaseRow) (order []string, byHeading map[string][]domain.CaseRow) {
	byHeading = map[string][]domain.CaseRow{}
	for _, c := range rows {
		if _, seen := byHeading[c.Group]; !seen {
			order = append(order, c.Group)
		}
		byHeading[c.Group] = append(byHeading[c.Group], c)
	}
	return order, byHeading
}

// historyOf is how one case came out in each of runs, oldest first, a gap where a run has no such case.
func historyOf(c domain.CaseRow, runs []runInput) caseHistory {
	h := caseHistory{Case: c.Case, Word: c.Result, Tone: outcomeTone(c.Outcome)}
	for _, r := range slices.Backward(runs) {
		m := markView{Case: c.Case, Gap: true}
		if j := slices.IndexFunc(r.Rows, func(x domain.CaseRow) bool { return x.Case == c.Case }); j >= 0 {
			m = markOf(r.Rows[j])
		}
		h.Marks = append(h.Marks, m)
	}
	return h
}

// typicalTook is the median of how long the runs that ended took, empty when none ended, and how many it is of.
func typicalTook(tasks []domain.Task) (string, int) {
	var spans []time.Duration
	for _, t := range tasks {
		if !t.EndedAt.IsZero() {
			spans = append(spans, t.EndedAt.Sub(t.CreatedAt))
		}
	}
	if len(spans) == 0 {
		return "", 0
	}
	slices.Sort(spans)
	mid := spans[len(spans)/2]
	if len(spans)%2 == 0 {
		mid = (spans[len(spans)/2-1] + spans[len(spans)/2]) / 2
	}
	return words(mid), len(spans)
}

// startsView is the Starts of a saved task in few words, with the glyph that stands for what starts it.
type startsView struct{ Glyph, Word, Text string }

// startsShort says what starts a spec in the fewest words: "pull requests", "Mon 09:00" or "by hand".
func (s *server) startsShort(spec domain.TaskSpec) startsView {
	var parts []string
	v := startsView{Glyph: "hand", Word: "by hand"}
	if spec.On.PullRequest != nil {
		v = startsView{Glyph: "pr", Word: "pull request"}
		parts = append(parts, "pull requests")
	}
	for _, sc := range spec.On.Schedule {
		if len(parts) == 0 {
			v = startsView{Glyph: "clock", Word: "schedule"}
		}
		parts = append(parts, s.shortSchedule(sc))
	}
	v.Text = "by hand"
	if len(parts) > 0 {
		v.Text = strings.Join(parts, ", ")
	}
	return v
}

var weekdays = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// shortSchedule words a schedule entry as "Mon 09:00", "Daily 06:30" or "Weekdays 09:00" when its cron is a time on some
// weekdays, and otherwise as the page words it, so an entry that is not plain is never made to look plain.
func (s *server) shortSchedule(sc domain.ScheduleOn) string {
	if text, ok := plainCron(sc.Cron); ok {
		return text
	}
	w := s.scheduleWords(sc)
	return strings.ToUpper(w[:1]) + w[1:]
}

func plainCron(cron string) (string, bool) {
	f := strings.Fields(cron)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" {
		return "", false
	}
	min, errM := strconv.Atoi(f[0])
	hour, errH := strconv.Atoi(f[1])
	if errM != nil || errH != nil || min < 0 || min > 59 || hour < 0 || hour > 23 {
		return "", false
	}
	at := fmt.Sprintf("%02d:%02d", hour, min)
	switch f[4] {
	case "*":
		return "Daily " + at, true
	case "1-5":
		return "Weekdays " + at, true
	}
	var days []string
	for _, d := range strings.Split(f[4], ",") {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 || n > 7 {
			return "", false
		}
		days = append(days, weekdays[n%7])
	}
	return strings.Join(days, ", ") + " " + at, true
}

// lastRun is a saved task's newest task as the list shows it: the glyph of how it came out, its line in the task's own
// words and its age. Tone is wait for a run that waits on, or ended on, something a person must look at.
type lastRun struct {
	Glyph, Word, Tone, Line, Age, Href string
}

// lastRunOf reads a listing of a saved task's newest task. ask is the question the task waits on, if it does.
func lastRunOf(l domain.TaskListing, ask string, now time.Time) lastRun {
	t := l.Task
	run := lastRun{Age: shortAgo(now, t.CreatedAt), Href: "/tasks/" + string(t.ID), Line: cmp.Or(l.Result.Counts, l.Result.Line)}
	switch g := t.State.Group(); {
	case t.State == domain.Waiting:
		run.Glyph, run.Word, run.Tone, run.Line = "needs", "Needs you", "wait", cmp.Or(ask, run.Line, "Waiting for an answer")
	case g == domain.GroupFailed:
		run.Glyph, run.Word, run.Tone, run.Line = "failed", "Failed", "bad", cmp.Or(domain.FirstLine(t.Failure), run.Line)
	case g == domain.GroupDone:
		o := l.Result.Worst
		run.Glyph, run.Word, run.Tone = outcomeGlyph(o), outcomeWord(o), outcomeTone(o)
	case g == domain.GroupRunning, g == domain.GroupQueued:
		run.Glyph, run.Word, run.Line = "working", "Working", cmp.Or(run.Line, "Working")
	default:
		run.Glyph, run.Word, run.Line = "closed", "Closed", cmp.Or(run.Line, "Closed")
	}
	return run
}

// outcomeWord names an outcome for a screen reader; none stands for a task that ended with no case row.
func outcomeWord(o domain.Outcome) string {
	switch o {
	case domain.OutcomeFail:
		return "Failed"
	case domain.OutcomeLook:
		return "Looks off"
	case domain.OutcomeBlocked:
		return "Blocked"
	case domain.OutcomeSkip:
		return "Skipped"
	case domain.OutcomePass:
		return "Done"
	}
	return "Done"
}
