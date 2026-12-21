package web

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// knownTasks is a TaskReader that loads the tasks it holds and answers not found for any other.
type knownTasks struct {
	TaskReader
	tasks map[domain.TaskID]domain.Task
}

func (l knownTasks) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	if t, ok := l.tasks[id]; ok {
		return t, nil
	}
	return domain.Task{}, domain.ErrNotFound
}

func (l knownTasks) get(id domain.TaskID) (domain.Task, error) {
	return l.Load(context.Background(), id)
}

func taskOfSaved(id domain.TaskID, name string, state domain.State) domain.Task {
	t := taskIn(id, state)
	t.Spec = &domain.Spec{Name: domain.SpecName(name), File: "tasks/" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + ".yaml"}
	return t
}

// startedByTask makes t a task that parent started with input, as an event of the task source.
func startedByTask(t *testing.T, task domain.Task, parent domain.TaskID, input string) domain.Task {
	t.Helper()
	raw, err := json.Marshal(domain.TaskStartContext{Parent: parent, Saved: task.Spec.Name, Input: input})
	if err != nil {
		t.Fatal(err)
	}
	task.Event = &domain.Event{Source: domain.TaskSource, Group: "input-a", Rev: "task-" + domain.Revision(task.ID), Context: raw}
	task.StartedBy = domain.EventStarterPrefix + "task"
	return task
}

const tooManyStarts = "this run has started 3 tasks already, the most a run starts"

func TestEachTaskATaskStartedIsARowWithItsSavedTasksNameNumberAndState(t *testing.T) {
	child := taskOfSaved("57", "Project map", domain.Running)
	done := taskOfSaved("58", "Prepare", domain.Done)
	l := knownTasks{tasks: map[domain.TaskID]domain.Task{"57": child, "58": done}}
	rows := (&script{id: "41"}).setUp().
		note(min2(1, 0), domain.PhaseTaskStarted, "#57 Project map").
		note(min2(2, 0), domain.PhaseTaskStarted, "#58 Prepare").rows
	got := startedRowsOf(rows, l.get, start.Add(20*time.Minute))
	want := []startedRow{
		{ID: "57", Href: "/tasks/57", Title: "Project map", Meta: "Running · 20m", Glyph: "working", State: "Running"},
		{ID: "58", Href: "/tasks/58", Title: "Prepare", Meta: "Done", Glyph: "done", State: "Done"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows = %+v, want %+v", got, want)
	}
}

func TestAStartedTaskThatCannotBeReadIsStillARowThatLinksToIt(t *testing.T) {
	rows := (&script{id: "41"}).note(sec(5), domain.PhaseTaskStarted, "#57 Project map").rows
	got := startedRowsOf(rows, knownTasks{}.get, start)
	if len(got) != 1 || got[0].Title != "Project map" || got[0].Href != "/tasks/57" || got[0].Meta != "" {
		t.Errorf("rows = %+v, want one linked row named for the note", got)
	}
}

func TestARefusedStartIsARowThatSaysWhyAndLinksNowhere(t *testing.T) {
	rows := (&script{id: "41"}).note(sec(5), domain.PhaseTaskRefused, tooManyStarts).rows
	got := startedRowsOf(rows, knownTasks{}.get, start)
	want := []startedRow{{Title: "Did not start a task", Refused: tooManyStarts}}
	if !slices.Equal(got, want) {
		t.Errorf("rows = %+v, want %+v", got, want)
	}
}

func TestARefusedStartThatNamesTheSavedTaskIsTitledForIt(t *testing.T) {
	for name, c := range map[string]struct{ asked, title string }{
		"a name":        {"Project map", "Did not start Project map"},
		"no name":       {"", "Did not start a task"},
		"a name in <b>": {"<b>map</b>", "Did not start <b>map</b>"},
	} {
		detail := domain.RefusedStartDetail(c.asked, tooManyStarts)
		rows := (&script{id: "41"}).note(sec(5), domain.PhaseTaskRefused, detail).rows
		got := startedRowsOf(rows, knownTasks{}.get, start)
		want := []startedRow{{Title: c.title, Refused: tooManyStarts}}
		if !slices.Equal(got, want) {
			t.Errorf("%s: rows = %+v, want %+v", name, got, want)
		}
	}
}

func TestARefusedStartTitleShowsOnThePageWithItsReasonUnderIt(t *testing.T) {
	s := &server{deps: Deps{Tasks: knownTasks{}, Now: func() time.Time { return start }}}
	task := taskOfSaved("41", "Regression check", domain.Done)
	rows := (&script{id: "41"}).setUp().note(min2(1, 0), domain.PhaseTaskRefused, domain.RefusedStartDetail("Project map", tooManyStarts)).rows
	v := s.run(context.Background(), task, rows)
	s.markStarts(context.Background(), &v, task, rows)
	var html strings.Builder
	if err := runBody(v, "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	out := html.String()
	made := out[strings.Index(out, "What the task made"):]
	wantIn(t, "what the task made", made, "Did not start Project map", tooManyStarts)
	if strings.Contains(made, "&#34;Project map&#34;") || strings.Contains(made, "Did not start a task") {
		t.Errorf("the row shows the stored detail raw or the old title: %s", made)
	}
}

func TestATaskThatStartedNothingHasNoStartedRows(t *testing.T) {
	rows := (&script{id: "41"}).setUp().rows
	if got := startedRowsOf(rows, knownTasks{}.get, start); len(got) != 0 {
		t.Errorf("rows = %+v", got)
	}
}

func TestTheTaskThatStartedAnotherIsALinkedRowWithItsState(t *testing.T) {
	parent := taskOfSaved("41", "Regression check", domain.Done)
	child := startedByTask(t, taskOfSaved("57", "Project map", domain.Running), "41", "Work need guest-with-cart.")
	l := knownTasks{tasks: map[domain.TaskID]domain.Task{"41": parent}}
	got := startedByRowOf(child, l.get, start)
	want := &startedRow{ID: "41", Href: "/tasks/41", Lead: "Started by ", Title: "Regression check", Meta: "Done", Glyph: "done", State: "Done"}
	if got == nil || *got != *want {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if got := startedByRowOf(taskOfSaved("9", "Project map", domain.Running), l.get, start); got != nil {
		t.Errorf("a task nobody started has a starter row: %+v", got)
	}
	if got := startedByRowOf(child, knownTasks{}.get, start); got == nil || got.Title != "task" || got.ID != "41" {
		t.Errorf("a starter that cannot be read = %+v, want a row that still names its number", got)
	}
}

func TestTheInputATaskWasGivenIsLabelledWithWhoGaveIt(t *testing.T) {
	prompt := "Keep the map true.\n\nWork need guest-with-cart: a cart.\nTwo items."
	input := "Work need guest-with-cart: a cart.\nTwo items."
	got := labelInput(prompt, input, "Regression check #41")
	want := []string{"Keep the map true.", "Input from Regression check #41:\n" + input}
	if !slices.Equal(got, want) {
		t.Errorf("paragraphs = %q, want %q", got, want)
	}
	if got := labelInput(prompt, "", "Regression check #41"); !slices.Equal(got, paragraphs(prompt)) {
		t.Errorf("no input changed the prompt: %q", got)
	}
	if got := labelInput("An edited prompt.", input, "Regression check #41"); !slices.Equal(got, []string{"An edited prompt."}) {
		t.Errorf("a prompt that does not end in the input changed: %q", got)
	}
}

func TestTheStartedTasksPageNamesItsStarterAndTheInputItWasGiven(t *testing.T) {
	input := "Work need guest-with-cart."
	task := startedByTask(t, taskOfSaved("57", "Project map", domain.Running), "41", input)
	task.Prompt = "Keep the map true.\n\n" + input
	l := knownTasks{tasks: map[domain.TaskID]domain.Task{"41": taskOfSaved("41", "Regression check", domain.Done)}}
	s := &server{deps: Deps{Tasks: l, Now: func() time.Time { return start.Add(time.Minute) }}}
	rows := (&script{id: "57"}).setUp().rows
	v := s.run(context.Background(), task, rows)
	s.markStarts(context.Background(), &v, task, rows)

	if v.StartedBy == nil || v.StartedBy.Lead+v.StartedBy.Title != "Started by Regression check" {
		t.Fatalf("StartedBy = %+v", v.StartedBy)
	}
	if v.Facts.By != "Regression check #41" {
		t.Errorf("Facts.By = %q", v.Facts.By)
	}
	src := v.Thread.Items[0]
	if src.Kind != itemSource || src.Line != "Project map · Regression check #41" || src.Paras[len(src.Paras)-1] != "Input from Regression check #41:\n"+input {
		t.Errorf("source line = %q, paragraphs %q", src.Line, src.Paras)
	}
	var html strings.Builder
	if err := runBody(v, "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	wantIn(t, "page", html.String(), `href="/tasks/41"`, "Started by Regression check", "Input from Regression check #41:")
}

func TestATaskThatStartedATaskDoesNotSayNothingLeftTheBoxButARefusedStartDoesNotCount(t *testing.T) {
	s := &server{deps: Deps{Tasks: knownTasks{tasks: map[domain.TaskID]domain.Task{"57": taskOfSaved("57", "Project map", domain.Running)}}, Now: func() time.Time { return start }}}
	task := taskOfSaved("41", "Regression check", domain.Done)
	none := func(rows []domain.EventRow) string {
		v := s.run(context.Background(), task, rows)
		if v.Produced.None == "" {
			t.Fatal("a done task that made nothing has no sentence for it before the starts are read")
		}
		s.markStarts(context.Background(), &v, task, rows)
		return v.Produced.None
	}
	if got := none((&script{id: "41"}).note(sec(5), domain.PhaseTaskStarted, "#57 Project map").rows); got != "" {
		t.Errorf("a task that started a task says %q", got)
	}
	if got := none((&script{id: "41"}).note(sec(5), domain.PhaseTaskRefused, tooManyStarts).rows); got != "Nothing left the Box." {
		t.Errorf("a task whose only start was refused says %q", got)
	}
}

func TestTheStartedTasksPageDoesNotRepeatItsStarterAfterTheRepository(t *testing.T) {
	task := startedByTask(t, taskOfSaved("57", "Project map", domain.Running), "41", "")
	s := &server{deps: Deps{Tasks: knownTasks{tasks: map[domain.TaskID]domain.Task{"41": taskOfSaved("41", "Regression check", domain.Done)}}, Now: func() time.Time { return start }}}
	v := s.run(context.Background(), task, nil)
	v.Subject = "started by task #41"
	s.markStarts(context.Background(), &v, task, nil)
	if v.Subject != "" {
		t.Errorf("the repository line says %q, and the Started by row says it already", v.Subject)
	}
}

func TestThePageOfATaskThatStartedTasksListsThemUnderWhatItMade(t *testing.T) {
	l := knownTasks{tasks: map[domain.TaskID]domain.Task{"57": taskOfSaved("57", "Project map", domain.Running)}}
	s := &server{deps: Deps{Tasks: l, Now: func() time.Time { return start.Add(20 * time.Minute) }}}
	task := taskOfSaved("41", "Regression check", domain.Done)
	rows := (&script{id: "41"}).setUp().
		note(min2(1, 0), domain.PhaseTaskStarted, "#57 Project map").
		note(min2(2, 0), domain.PhaseTaskRefused, tooManyStarts).rows
	v := s.run(context.Background(), task, rows)
	s.markStarts(context.Background(), &v, task, rows)
	var html strings.Builder
	if err := runBody(v, "activity").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	out := html.String()
	made := out[strings.Index(out, "What the task made"):]
	wantIn(t, "what the task made", made, `href="/tasks/57"`, "Project map", "#57", "Running · 20m", "Did not start a task", tooManyStarts)
	if strings.Contains(out, "Started by Regression") || strings.Contains(out, "aria-label=\"Started by\"") {
		t.Errorf("a task nobody started says who started it")
	}
}

func listRow(id, parent, saved string) rowView {
	r := rowView{ID: id, Href: "/tasks/" + id, Title: "task " + id, Spec: saved, Repo: "example-org/shop-web"}
	if parent != "" {
		r.Parent, r.Who = parent, "#"+parent
	}
	return r
}

func rowIDs(rows []rowView) string {
	var out []string
	for _, r := range rows {
		s := r.ID
		if r.Under {
			s = "^" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestAStartedTaskNestsUnderItsStarterWhenBothAreOnThePage(t *testing.T) {
	other := listRow("60", "", "PR evidence")
	parent := listRow("41", "", "Regression check")
	a := listRow("57", "41", "Project map")
	b := listRow("56", "41", "Prepare")
	// The list is newest first: the two started tasks, another task, then their starter.
	rows := nested([]rowView{a, b, other, parent})
	if got := rowIDs(rows); got != "60 41 ^56 ^57" {
		t.Errorf("rows = %s, want the starter followed by what it started, oldest first", got)
	}
	for _, r := range rows {
		if r.From != "" {
			t.Errorf("row %s nested and still says %q", r.ID, r.From)
		}
	}
}

func TestAStartedTaskWhoseStarterIsNotOnThePageShowsFlatWithWhereItCameFrom(t *testing.T) {
	child := listRow("57", "41", "Project map")
	child.ParentSaved = "Regression check"
	other := listRow("60", "", "PR evidence")
	rows := nested([]rowView{child, other})
	if got := rowIDs(rows); got != "57 60" {
		t.Fatalf("rows = %s", got)
	}
	if rows[0].Under || rows[0].From != "from Regression check" || rows[0].Who != "#41" {
		t.Errorf("row = %+v, want flat with the saved task and the number", rows[0])
	}
}

func TestStartedTasksNestInsideTheGroupTheirStarterIsIn(t *testing.T) {
	parent := rowView{ID: "41", Repo: "example-org/shop-web", Group: domain.GroupDone}
	child := rowView{ID: "57", Repo: "example-org/shop-web", Group: domain.GroupRunning, Parent: "41", ParentSaved: "Regression check", Who: "#41"}
	byRepo := groupsOf([]rowView{child, parent}, layoutRepo)
	if len(byRepo) != 1 || rowIDs(byRepo[0].Rows) != "41 ^57" {
		t.Errorf("by repository: %+v", byRepo)
	}
	byState := groupsOf([]rowView{child, parent}, layoutState)
	if len(byState) != 2 || byState[0].Rows[0].Under || byState[0].Rows[0].From != "from Regression check" {
		t.Errorf("by state a starter in another group is not above, so the row shows flat with where it came from: %+v", byState)
	}
}

func TestTheListNamesTheSavedTaskOfAStarterOffThePageByReadingIt(t *testing.T) {
	s := &server{deps: Deps{Tasks: knownTasks{tasks: map[domain.TaskID]domain.Task{"41": taskOfSaved("41", "Regression check", domain.Done)}}}}
	child := startedByTask(t, taskOfSaved("57", "Project map", domain.Running), "41", "")
	onPage := startedByTask(t, taskOfSaved("58", "Prepare", domain.Running), "40", "")
	items := []domain.TaskListing{{Task: child}, {Task: onPage}, {Task: taskOfSaved("40", "Other check", domain.Done)}, {Task: taskOfSaved("9", "Plain", domain.Done)}}
	rows := []rowView{{ID: "57"}, {ID: "58"}, {ID: "40", Spec: "Other check"}, {ID: "9"}}
	s.markStarters(context.Background(), items, rows)
	if rows[0].Parent != "41" || rows[0].ParentSaved != "Regression check" || rows[0].Who != "#41" {
		t.Errorf("a starter off the page: %+v", rows[0])
	}
	if rows[1].Parent != "40" || rows[1].ParentSaved != "Other check" {
		t.Errorf("a starter on the page is named from its own row: %+v", rows[1])
	}
	if rows[3].Parent != "" || rows[3].Who != "" {
		t.Errorf("a task nobody started: %+v", rows[3])
	}
}

func TestATaskRowShowsItNestedOrWhereItCameFrom(t *testing.T) {
	render := func(r rowView) string {
		var html strings.Builder
		if err := taskRow(r, false).Render(context.Background(), &html); err != nil {
			t.Fatal(err)
		}
		return html.String()
	}
	if got := render(rowView{ID: "57", Title: "Project map", Under: true}); !strings.Contains(got, "mo-task-under") {
		t.Errorf("a nested row has no mark: %s", got)
	}
	got := render(rowView{ID: "57", Title: "Project map", From: "from Regression check", Who: "#41"})
	wantIn(t, "flat row", got, "from Regression check", "#41")
	if strings.Contains(got, "mo-task-under") {
		t.Errorf("a flat row is marked as nested")
	}
}

func TestASavedTaskThatListsTasksReadsThemInAMayStartRow(t *testing.T) {
	spec := readingSpec(t)
	spec.Tasks = []domain.SpecName{"Project map", "Prepare"}
	var got readRow
	for _, r := range (&server{}).specReading(spec) {
		if r.Key == "permissions.tasks" {
			got = r
		}
	}
	if readingText(got) != "May start [permissions.tasks] | Project map | Prepare" {
		t.Errorf("row = %q", readingText(got))
	}
	for _, r := range (&server{}).specReading(readingSpec(t)) {
		if r.Key == "permissions.tasks" {
			t.Errorf("a saved task that lists none has a row: %+v", r)
		}
	}
}
