package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// taskStartsView is on a Run page the tasks the task started, and the starts it was refused, in the order they came, and the
// task that started it, nil for a task a person or an event started.
type taskStartsView struct {
	Started   []startedRow
	StartedBy *startedRow
}

// loadTask reads a task by number, for the rows that name the tasks a task started or the one that started it.
type loadTask func(domain.TaskID) (domain.Task, error)

// startRecord is a note a task wrote when it started a saved task, or asked to and was refused. name is the saved task
// it started, or the one it asked for, which a note written before the name was kept leaves empty.
type startRecord struct {
	id            domain.TaskID
	name, refused string
}

// taskStartNotes reads the notes of rows that say a task started a task or was refused, in the order they were written.
func taskStartNotes(rows []domain.EventRow) []startRecord {
	var out []startRecord
	seen := map[domain.TaskID]bool{}
	for _, r := range rows {
		var d domain.NoteData
		if r.Kind != domain.KindNote || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		phase, detail := domain.NotePhase(d.Text)
		switch phase {
		case domain.PhaseTaskRefused:
			asked, reason := domain.ReadRefusedStart(detail)
			out = append(out, startRecord{name: asked, refused: reason})
		case domain.PhaseTaskStarted:
			num, name, _ := strings.Cut(strings.TrimPrefix(detail, "#"), " ")
			if id := domain.TaskID(num); !seen[id] {
				seen[id] = true
				out = append(out, startRecord{id: id, name: name})
			}
		}
	}
	return out
}

// startedRowOf draws a task as a row: its saved task's name and number, then its state, with how long it has run while
// it runs.
func startedRowOf(t domain.Task, now time.Time) startedRow {
	r := rowView{Group: t.State.Group(), Asking: t.WaitsForPerson(), Idle: t.Idle()}
	meta := r.stateWord()
	if r.Group == domain.GroupRunning {
		meta += " · " + shortSpan(now.Sub(t.CreatedAt))
	}
	return startedRow{ID: string(t.ID), Href: "/tasks/" + string(t.ID), Title: taskTitle(t), Meta: meta, Glyph: r.glyph(), State: r.stateWord()}
}

// shortSpan words a length of time in its largest unit: 40s, 20m, 3h or 2d.
func shortSpan(d time.Duration) string {
	switch d = max(d, 0); {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// unreadRow is a row for a task that cannot be read: its number and a link, and no state.
func unreadRow(id domain.TaskID, title string) startedRow {
	return startedRow{ID: string(id), Href: "/tasks/" + string(id), Title: title, Glyph: "skip"}
}

// startedRowsOf are the rows of "What the task made" for the tasks the task started, and for each start it was refused,
// in the order its notes say.
func startedRowsOf(rows []domain.EventRow, load loadTask, now time.Time) []startedRow {
	var out []startedRow
	for _, n := range taskStartNotes(rows) {
		if n.refused != "" {
			out = append(out, startedRow{Title: "Did not start " + cmp.Or(n.name, "a task"), Refused: n.refused})
			continue
		}
		t, err := load(n.id)
		if err != nil {
			out = append(out, unreadRow(n.id, n.name))
			continue
		}
		out = append(out, startedRowOf(t, now))
	}
	return out
}

// startedByRowOf is the row for the task that started t, and nil for a task nobody started.
func startedByRowOf(t domain.Task, load loadTask, now time.Time) *startedRow {
	id, ok := t.StartedByTask()
	if !ok || id == "" {
		return nil
	}
	row := unreadRow(id, "task")
	if p, err := load(id); err == nil {
		row = startedRowOf(p, now)
	}
	row.Lead = "Started by "
	return &row
}

// startInput is the text a task was given when another task started it.
func startInput(t domain.Task) string {
	if t.Event == nil || t.Event.Source != domain.TaskSource {
		return ""
	}
	var c domain.TaskStartContext
	if json.Unmarshal(t.Event.Context, &c) != nil {
		return ""
	}
	return strings.TrimSpace(c.Input)
}

// inputsGiven is the paragraph that names the inputs a task was given by name, under the name of the task that gave
// them when one did, one per line in the order of their names; none when it was given none.
func inputsGiven(inputs map[string]string, from string) []string {
	if len(inputs) == 0 {
		return nil
	}
	head := "Inputs:"
	if from != "" {
		head = "Inputs from " + from + ":"
	}
	lines := []string{head}
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		lines = append(lines, name+": "+inputs[name])
	}
	return []string{strings.Join(lines, "\n")}
}

// labelInput reads a prompt as paragraphs, with the input that ends it set apart under the name of who gave it. A prompt
// that does not end in the input is read as it is.
func labelInput(prompt, input, from string) []string {
	input = strings.TrimSpace(input)
	before, ok := strings.CutSuffix(strings.TrimSpace(prompt), input)
	if input == "" || !ok {
		return paragraphs(prompt)
	}
	return append(paragraphs(before), "Input from "+from+":\n"+input)
}

func (s *server) taskLoader(ctx context.Context) loadTask {
	return func(id domain.TaskID) (domain.Task, error) {
		if s.deps.Tasks == nil {
			return domain.Task{}, domain.ErrNotFound
		}
		return s.deps.Tasks.Load(ctx, id)
	}
}

// markStarts puts on the page the tasks t started and the task that started it, and names that task and the input it
// gave where the page says who started t. Whoever started t, the page lists the inputs t was given by name.
func (s *server) markStarts(ctx context.Context, v *runView, t domain.Task, rows []domain.EventRow) {
	load, now := s.taskLoader(ctx), s.now()
	v.Started = startedRowsOf(rows, load, now)
	if slices.ContainsFunc(v.Started, func(r startedRow) bool { return r.Refused == "" }) {
		v.Produced.None = ""
	}
	by := ""
	if v.StartedBy = startedByRowOf(t, load, now); v.StartedBy != nil {
		by = v.StartedBy.Title + " #" + v.StartedBy.ID
		v.Facts.By, v.Subject = by, ""
	}
	first := v.Thread.Items
	if len(first) == 0 || first[0].Kind != itemSource || t.Spec == nil {
		return
	}
	if by != "" {
		first[0].Line = string(t.Spec.Name) + " · " + by
		first[0].Paras = labelInput(t.Prompt, startInput(t), by)
	}
	if t.Event != nil {
		first[0].Paras = append(first[0].Paras, inputsGiven(domain.EventInputs(t.Event.Context), by)...)
	}
}

// markStarters says on each row of a list the task that started it, with that task's saved task: from the rows of the
// page when it is among them, else by reading it.
func (s *server) markStarters(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	names := map[string]string{}
	for _, r := range rows {
		names[r.ID] = r.Spec
	}
	load := s.taskLoader(ctx)
	for i, it := range items {
		if parent, ok := it.Task.StartedByTask(); ok && parent != "" {
			rows[i].Parent, rows[i].ParentSaved, rows[i].Who = string(parent), savedNameOf(parent, names, load), "#"+string(parent)
		}
	}
}

// savedNameOf is the saved task of task id: from names when the page holds it, else read, and kept in names.
func savedNameOf(id domain.TaskID, names map[string]string, load loadTask) string {
	if name, found := names[string(id)]; found {
		return name
	}
	var name string
	if p, err := load(id); err == nil && p.Spec != nil {
		name = string(p.Spec.Name)
	}
	names[string(id)] = name
	return name
}

// nested puts each started task right under the task that started it when both are among rows, oldest first, and says
// where a started task whose starter is not among them came from. rows come newest first. A task that was started by a
// task is never a starter, so one level is all there is.
func nested(rows []rowView) []rowView {
	starters := map[string]bool{}
	for _, r := range rows {
		if r.Parent == "" {
			starters[r.ID] = true
		}
	}
	under := map[string][]rowView{}
	var top []rowView
	for _, r := range rows {
		switch {
		case r.Parent != "" && starters[r.Parent]:
			r.Under = true
			under[r.Parent] = append(under[r.Parent], r)
		case r.Parent != "":
			r.From = "from " + cmp.Or(r.ParentSaved, "a task")
			top = append(top, r)
		default:
			top = append(top, r)
		}
	}
	if len(under) == 0 {
		return top
	}
	out := make([]rowView, 0, len(rows))
	for _, r := range top {
		out = append(out, r)
		kids := under[r.ID]
		slices.Reverse(kids)
		out = append(out, kids...)
	}
	return out
}
