package web

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// waitView says what a waiting task waits for and why. Waits is the line under the conversation that says what the
// task waits for. Head is the bold title of the wait card, which says why, and ends with the tasks holding the slots,
// linked. More is the sentence under it, and Lead with In a sentence that links the page where a person can change
// that. Text is the plain line for the JSON. Screen is the last lines of a blocked agent's screen.
type waitView struct {
	Kind  domain.WaitKind
	Text  string
	Tasks []string
	// Boxes names the held Boxes that take slots, after the Tasks.
	Boxes  []string
	Waits  string
	Head   string
	More   string
	Lead   string
	In     *settingsSection
	Screen string
	// Short is the row tail and tag where waitShort words the kind too broadly, such as which tasks it waits for.
	Short string
	// Named tells that Text already names the Tasks, so Line adds none.
	Named bool
	// Mine tells a prompt only a person can answer that reaches the viewer, who alone sees it as needing them, and
	// Others one that waits for the person who started the task, someone else.
	Mine, Others bool
}

// waitShort is the reason as the row tail and the tag beside the run title say it.
var waitShort = map[domain.WaitKind]string{
	domain.WaitNoMachine:    "queued for a host",
	domain.WaitReconnecting: "queued for a host",
	domain.WaitDraining:     "queued for a host",
	domain.WaitSlotsTaken:   "queued for a free slot",
	domain.WaitUpdating:     "queued for hosts to update",
	domain.WaitModelLimit:   "waiting for the usage limit",
	domain.WaitPerson:       "needs you",
	domain.WaitBehindRun:    "waiting for its turn",
	domain.WaitStartedTasks: "waiting for its started tasks",
	domain.WaitSlotBack:     "waiting for a free slot",
	domain.WaitBoxSlot:      "its Box waits for a free slot",
	domain.WaitMachineSmall: "queued for a bigger host",
	domain.WaitOtherMachine: "queued for a host",
	domain.WaitRunnerOld:    "queued for a newer runner",
	domain.WaitInBox:        "queued for its Box",
}

// shortWait is the short reason for a task that holds slots slots. A task that holds more than one waits for that many.
func shortWait(kind domain.WaitKind, slots int) string {
	if kind == domain.WaitSlotsTaken && slots > 1 {
		return fmt.Sprintf("queued for %d free slots", slots)
	}
	return waitShort[kind]
}

// waitOf is a wait that waits for waits because of head, with more under it. Its plain line says each once.
func waitOf(kind domain.WaitKind, waits, head, more string) *waitView {
	text := waits
	for _, s := range []string{head, more} {
		if s != "" && s != waits {
			text += " " + s
		}
	}
	return &waitView{Kind: kind, Waits: waits, Head: head, More: more, Text: text}
}

// changeIn ends the card with lead and a link to the section where a person can change what holds the task.
func (v *waitView) changeIn(lead, key string) *waitView {
	for i, s := range settingsSections {
		if s.Key == key {
			v.Lead, v.In = lead, &settingsSections[i]
		}
	}
	return v
}

// holding says in v that the task waits for slots free slots, where it holds more than one. A wait for anything but
// slots, and a task that holds one, read as they did.
func (v *waitView) holding(slots int) *waitView {
	if v == nil || v.Kind != domain.WaitSlotsTaken || slots < 2 {
		return v
	}
	many := fmt.Sprintf("%d free slots", slots)
	v.Waits = strings.Replace(v.Waits, "a free slot", many, 1)
	v.Text = strings.Replace(v.Text, "a free slot", many, 1)
	v.Short = shortWait(v.Kind, slots)
	return v
}

// saying gives v the plain line the JSON says, where the page words the wait its own way.
func (v *waitView) saying(text string) *waitView {
	v.Text = text
	return v
}

// waitViewOf words w, or gives nil when nothing holds the task back. Machines are the rows w names by id.
func waitViewOf(w domain.Wait, ms ...domain.Machine) *waitView {
	if w.Only != "" {
		if v := onlyView(w, ms); v != nil {
			return v
		}
	}
	switch w.Kind {
	case domain.WaitNoMachine:
		return waitOf(w.Kind, "Queued for a host.", "No host is linked.", "").changeIn("Link one in", "hosts")
	case domain.WaitReconnecting:
		return waitOf(w.Kind, "Queued for a host.", reconnectingText(w, ms), "")
	case domain.WaitDraining:
		return waitOf(w.Kind, "Queued for a host.", "Every host is draining and takes no new tasks.", "").changeIn("Change that in", "hosts")
	case domain.WaitSlotsTaken:
		if len(w.Holders) == 0 && len(w.Boxes) == 0 {
			return waitOf(w.Kind, "Queued for a free slot.", "Every host's slots are taken.", "")
		}
		v := waitOf(w.Kind, "Queued for a free slot.", "Every host's slots are taken by", "")
		for _, id := range w.Holders {
			v.Tasks = append(v.Tasks, string(id))
		}
		return v.naming(w, personNames{})
	case domain.WaitUpdating:
		return waitOf(w.Kind, "Queued for a host to finish updating.", updatingText(w, ms), "")
	case domain.WaitHostShort:
		return shortView(w, ms)
	case domain.WaitBehindQueued:
		return behindQueuedView(w)
	case domain.WaitBehindWake:
		return behindWakeView(w)
	case domain.WaitMachineSmall:
		return smallView(w, ms)
	case domain.WaitOtherMachine:
		return otherView(w, ms)
	case domain.WaitRunnerOld:
		return waitOf(w.Kind, "Queued for a newer runner.", w.Detail, "")
	case domain.WaitModelLimit, domain.WaitPerson, domain.WaitBehindRun, domain.WaitStartedTasks, domain.WaitSlotBack, domain.WaitInBox, domain.WaitBoxSlot:
	}
	return nil
}

// behindQueuedView says a task waits behind the task ahead of it in the queue, first, which waits for first.Slots free slots on a
// machine that has them free for this one, and links it. Machines that each say another task name them all.
func behindQueuedView(w domain.Wait) *waitView {
	slots := "a free slot"
	if w.First.Slots > 1 {
		slots = fmt.Sprintf("%d free slots", w.First.Slots)
	}
	more := "It is ahead in the queue and waits for " + slots + "."
	if len(w.Tasks) > 1 {
		more = "They are ahead in the queue."
	}
	return queuedBehindView(w.Kind, w.Tasks, more)
}

// behindWakeView says a task waits behind the task that wakes first on a machine, which carries on once its slots fit.
func behindWakeView(w domain.Wait) *waitView {
	more := "It carries on first, when a slot is free."
	if len(w.Tasks) > 1 {
		more = "They carry on first, when a slot is free."
	}
	return queuedBehindView(w.Kind, w.Tasks, more)
}

// queuedBehindView says a task waits behind the tasks ids, and links them.
func queuedBehindView(kind domain.WaitKind, ids []domain.TaskID, more string) *waitView {
	names := make([]string, len(ids))
	marks := make([]string, len(ids))
	for i, id := range ids {
		names[i], marks[i] = string(id), "#"+string(id)
	}
	waits := "Queued behind " + strings.Join(marks, ", ") + "."
	return &waitView{
		Kind: kind, Waits: waits, Head: "Queued behind", More: more, Tasks: names,
		Text: waits + " " + more, Named: true, Short: "queued behind " + strings.Join(marks, ", "),
	}
}

// smallView says no linked machine is big enough for the task, and how many slots each has.
func smallView(w domain.Wait, ms []domain.Machine) *waitView {
	var has []string
	for _, id := range w.Machines {
		if i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == id }); i >= 0 && ms[i].Room != nil {
			has = append(has, fmt.Sprintf("%s has %d.", displayName(ms[i]), ms[i].Room.Slots))
		}
	}
	slots := fmt.Sprintf("%d slots", w.Slots)
	if w.Slots == 1 {
		slots = "1 slot"
	}
	return waitOf(w.Kind, "Queued for a bigger host.", "No linked host has "+slots+".", strings.Join(has, " "))
}

// otherView says the task prepares a machine that is not linked.
func otherView(w domain.Wait, ms []domain.Machine) *waitView {
	if len(w.Machines) == 0 {
		return nil
	}
	id := w.Machines[0]
	name := displayName(domain.Machine{ID: id, Name: machineNamed(ms, id)})
	return waitOf(w.Kind, "Queued for "+name+".", "This task prepares "+name+", which is not linked.", "")
}

// reconnectingText names the machine that was heard last and is expected to link again.
func reconnectingText(w domain.Wait, ms []domain.Machine) string {
	name := "A host"
	if len(w.Machines) > 0 {
		id := w.Machines[0]
		name = displayName(domain.Machine{ID: id, Name: machineNamed(ms, id)})
	}
	return name + " is reconnecting."
}

func machineNamed(ms []domain.Machine, id domain.RunnerID) string {
	if i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == id }); i >= 0 {
		return ms[i].Name
	}
	return ""
}

// shortView words the wait of a task that no machine takes as a host is short of something: the first shortage as the
// waits line and row tail, and each machine's detail under it. Machines are the rows w names by id.
func shortView(w domain.Wait, ms []domain.Machine) *waitView {
	var shorts []domain.HostShort
	for _, id := range w.Machines {
		if i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == id }); i >= 0 {
			shorts = append(shorts, ms[i].Short)
		}
	}
	if len(shorts) == 0 {
		return nil
	}
	details := make([]string, len(shorts))
	for i, s := range shorts {
		details[i] = s.Detail + "."
	}
	phase := shorts[0].Phase
	v := waitOf(w.Kind, strings.ToUpper(phase[:1])+phase[1:]+".", strings.Join(details, " "), "")
	v.Short = phase
	return v
}

// updatingText names each machine an update holds and each that is full. A machine refuses starts only while it waits
// for the starts in flight and restarts, so the task goes on when that ends, on the new build or the old one.
func updatingText(w domain.Wait, ms []domain.Machine) string {
	byID := map[domain.RunnerID]domain.Machine{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	var b strings.Builder
	for _, id := range w.Machines {
		m := byID[id]
		b.WriteString(displayName(domain.Machine{ID: id, Name: m.Name}) + " is updating to " + m.Update.Build + ". ")
	}
	for _, id := range w.Busy {
		b.WriteString(displayName(domain.Machine{ID: id, Name: byID[id].Name}) + " is full. ")
	}
	if len(w.Busy) == 0 && len(w.Machines) == 1 {
		b.WriteString("This task starts once it restarts or keeps its build.")
	} else {
		b.WriteString("This task starts on the first host free.")
	}
	return b.String()
}

// waitHead draws Head with a link on each task. It writes the markup itself, since a template puts a space around
// every expression, which would split a task from the comma after it.
func waitHead(v waitView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(html.EscapeString(v.Head))
		for i, id := range v.Tasks {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(" ")
			b.WriteString(`<a class="` + lnkClass + `" href="/tasks/` + url.PathEscape(id) + `">#` + html.EscapeString(id) + "</a>")
		}
		b.WriteString(html.EscapeString(v.boxesSaid()))
		if len(v.Tasks)+len(v.Boxes) > 0 {
			b.WriteString(".")
		}
		_, err := io.WriteString(w, b.String())
		return err //nolint:wrapcheck // the writer's own error
	})
}

// waitMore draws More, then Lead with the link to In and a full stop after it, for the same reason as waitHead.
func waitMore(v waitView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		parts := []string{}
		if v.More != "" {
			parts = append(parts, html.EscapeString(v.More))
		}
		if v.In != nil {
			parts = append(parts, html.EscapeString(v.Lead)+` <a class="`+lnkClass+`" href="`+html.EscapeString(v.In.Href)+`">`+html.EscapeString(v.In.Label)+"</a>.")
		}
		_, err := io.WriteString(w, strings.Join(parts, " "))
		return err //nolint:wrapcheck // the writer's own error
	})
}

// Line is the view as one plain line, for the JSON.
func (v waitView) Line() string {
	if len(v.Tasks)+len(v.Boxes) == 0 || v.Named {
		return v.Text
	}
	ids := make([]string, len(v.Tasks))
	for i, id := range v.Tasks {
		ids[i] = " #" + id
	}
	return v.Text + strings.Join(ids, ",") + v.boxesSaid() + "."
}

// boxesSaid is the held Boxes as they follow the tasks in a line, with its leading space.
func (v waitView) boxesSaid() string {
	if len(v.Boxes) == 0 {
		return ""
	}
	lead := " "
	if len(v.Tasks) > 0 {
		lead = " and "
	}
	return lead + strings.Join(v.Boxes, ", ")
}

// naming words the held Boxes of w with their owners as n names them.
func (v *waitView) naming(w domain.Wait, n personNames) *waitView {
	if v == nil {
		return nil
	}
	v.Boxes = nil
	for _, b := range w.Boxes {
		v.Boxes = append(v.Boxes, b.Said(n.label(b.Owner)))
	}
	return v
}

// waitsFor says what a task that has not been placed waits for. A machine table that cannot be read leaves the line out.
func (s *server) waitsFor(ctx context.Context, t domain.Task) *waitView {
	if v := s.heldWait(ctx, t); v != nil {
		return v
	}
	if t.State != domain.Queued {
		return nil
	}
	if ahead, ok := s.runAhead(ctx, t); ok {
		return behindView(t, ahead)
	}
	if t.InBox != "" {
		return s.boxWait(ctx, t)
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return nil
	}
	w := s.queuedWaits(ctx, ms, []domain.Task{t})[t.ID]
	owners := make([]domain.Person, len(w.Boxes))
	for i, b := range w.Boxes {
		owners[i] = b.Owner
	}
	return s.waitedFor(ctx, t, waitViewOf(w, ms...).holding(t.Slots()).naming(w, s.namesOf(ctx, owners...)))
}

// boxWait is the wait of a queued task started in a held Box, worded as the host's pass words it when it leaves the task
// queued: the Box's, never the host's queue. It is nil when the Box takes the task now or cannot be read.
func (s *server) boxWait(ctx context.Context, t domain.Task) *waitView {
	if s.deps.HeldBoxes == nil {
		return nil
	}
	all, err := s.deps.HeldBoxes.AllBoxes(ctx)
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(all, func(b domain.Box) bool { return b.Key == t.InBox })
	if i < 0 {
		return nil
	}
	if why, _ := all[i].Takes(t.ID); why != "" {
		return waitOf(domain.WaitInBox, "Queued for Box "+string(all[i].Name)+".", why, "")
	}
	return nil
}

// waitedFor says under v that the task that started t waits for it, which is why t goes ahead of older queued tasks.
// A task whose starter cannot be read, or does not wait for the tasks it started, says nothing more.
func (s *server) waitedFor(ctx context.Context, t domain.Task, v *waitView) *waitView {
	parent, byTask := t.StartedByTask()
	if v == nil || !byTask || parent == "" {
		return v
	}
	p, err := s.deps.Tasks.Load(ctx, parent)
	if err != nil || !p.WaitsForStarted() {
		return v
	}
	v.More = "#" + string(parent) + " waits for this task, so it goes ahead of older queued tasks."
	return v
}

// runAhead is the run that holds a queued task that another task started, which is not placed while an older run of its
// saved task works on its repository. A task nothing holds, or one whose run ahead cannot be read, has none.
func (s *server) runAhead(ctx context.Context, t domain.Task) (domain.Task, bool) {
	if _, byTask := t.StartedByTask(); !byTask {
		return domain.Task{}, false
	}
	ahead, found, err := s.deps.Tasks.RunAhead(ctx, t)
	return ahead, err == nil && found
}

// behindView says a started task waits for the run ahead of it to end, and links that run.
func behindView(t, ahead domain.Task) *waitView {
	who := string(ahead.Spec.Name) + " #" + string(ahead.ID)
	head := "Another run of " + string(ahead.Spec.Name) + " is working on " + t.Repo.Name() + ":"
	v := waitOf(domain.WaitBehindRun, "Waiting for "+who+" to end.", head, "This task starts when it ends. Runs of one saved task on a repository start in the order they were started.")
	v.Tasks = []string{string(ahead.ID)}
	return v.saying("Waiting for " + who + " to end. " + head)
}

func waitTag(v *waitView) string {
	if v == nil || v.Others {
		return ""
	}
	return cmp.Or(v.Short, waitShort[v.Kind])
}

// markWaits puts the short reason in the tail of each row whose task waits, from one read of the machines and the queue.
func (s *server) markWaits(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	if !slices.ContainsFunc(items, func(it domain.TaskListing) bool { return it.Task.State == domain.Queued }) {
		return
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return
	}
	waits := s.queuedWaits(ctx, ms, s.markBehind(ctx, items, rows))
	for i, it := range items {
		if w, ok := waits[it.Task.ID]; ok && it.Task.State == domain.Queued {
			rows[i].Wait = waitTag(waitViewOf(w, ms...).holding(it.Task.Slots()))
		}
	}
}

// markBehind marks each queued row that waits for a run ahead of it, and gives the other queued tasks.
func (s *server) markBehind(ctx context.Context, items []domain.TaskListing, rows []rowView) []domain.Task {
	var asked []domain.Task
	for i, it := range items {
		if it.Task.State != domain.Queued {
			continue
		}
		if ahead, ok := s.runAhead(ctx, it.Task); ok {
			rows[i].Wait = "waiting for " + string(ahead.Spec.Name) + " #" + string(ahead.ID) + " to end"
			continue
		}
		if it.Task.InBox != "" {
			rows[i].Wait = waitTag(s.boxWait(ctx, it.Task))
			continue
		}
		asked = append(asked, it.Task)
	}
	return asked
}
