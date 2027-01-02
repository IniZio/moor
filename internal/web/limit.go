package web

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// limitWait is the wait of a running task whose model host refused for a usage limit its desk proxy saw last. A task
// whose events cannot be read shows none.
func (s *server) limitWait(ctx context.Context, t domain.Task) *waitView {
	if t.State != domain.Running {
		return nil
	}
	l, at, held, err := task.CurrentLimit(ctx, s.deps.Tasks, t.ID)
	if err != nil || !held {
		return nil
	}
	return limitView(l, at, s.now(), t.Harness)
}

// limitView names the host and when its desk proxy reported the limit, at, and, only when its answer gave one, when the
// limit resets.
func limitView(l task.Limit, at, now time.Time, agent string) *waitView {
	head := l.Host + " reached its usage limit at " + utcClock(at, now) + "."
	more, api := "", ""
	switch {
	case l.Until.IsZero():
	case l.Until.After(now):
		more = "It resets at " + utcClock(l.Until, now) + "."
		api = more
	default:
		more = "It was to reset at " + utcClock(l.Until, now) + "; the wait ends at " + agentOr(agent, "the agent") + "'s next answer from it."
		api = "It was to reset at " + utcClock(l.Until, now) + "; the wait ends at the agent's next answer from it."
	}
	const waits = "Waiting for the model usage limit to reset."
	return waitOf(domain.WaitModelLimit, waits, head, more).saying(waitOf(domain.WaitModelLimit, waits, head, api).Text)
}

func utcClock(t, now time.Time) string {
	if t.UTC().Format(time.DateOnly) != now.UTC().Format(time.DateOnly) {
		return when(t) + " UTC"
	}
	return hhmm(t) + " UTC"
}

// heldWait is what holds a task with a session back: the tasks it started, an agent that needs a person, a Box
// that waits for a slot, then a model usage limit.
func (s *server) heldWait(ctx context.Context, t domain.Task) *waitView {
	if v := s.startsWait(ctx, t); v != nil {
		return v
	}
	if v := slotWait(t); v != nil {
		return v
	}
	if v := s.personWait(ctx, t); v != nil {
		return v
	}
	if v := s.slotAskWait(ctx, t); v != nil {
		return v
	}
	return s.limitWait(ctx, t)
}

// slotAskWait is the wait of a running task whose first Box waits for a free slot, as its host stored it last.
func (s *server) slotAskWait(ctx context.Context, t domain.Task) *waitView {
	if t.State != domain.Running || t.Runner == "" || s.deps.Machines == nil {
		return nil
	}
	m, err := s.deps.Machines.Machine(ctx, t.Runner)
	if err != nil || m.Room == nil {
		return nil
	}
	i := slices.IndexFunc(m.Room.Asks, func(q domain.QueuedTask) bool { return q.ID == t.ID })
	if i < 0 {
		return nil
	}
	w := domain.Wait{Kind: domain.WaitBoxSlot, Holders: m.Room.Holders, Boxes: m.Room.Boxes}
	owners := make([]domain.Person, len(w.Boxes))
	for n, b := range w.Boxes {
		owners[n] = b.Owner
	}
	return slotAskView(w, displayName(m), i).naming(w, s.namesOf(ctx, owners...))
}

func slotAskView(w domain.Wait, host string, ahead int) *waitView {
	more := "The Box starts by itself once a slot is free."
	if ahead > 0 {
		more = "Other tasks asked before it. " + more
	}
	head := host + "'s slots are taken by"
	if len(w.Holders)+len(w.Boxes) == 0 {
		head = host + " has no free slot."
	}
	v := waitOf(w.Kind, "Its Box waits for a free slot.", head, more)
	v.Text = "Its Box waits for a free slot. " + more + " " + head
	for _, id := range w.Holders {
		v.Tasks = append(v.Tasks, string(id))
	}
	return v
}

// markHeldRows draws each listed running task that a wait holds back as waiting, with the wait as its tail. A prompt
// only a person can answer needs the person it reaches alone: anyone else sees the task waiting.
func (s *server) markHeldRows(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	for i, it := range items {
		v := s.heldWait(ctx, it.Task)
		if v == nil {
			continue
		}
		rows[i].Group = groupWaiting
		rows[i].Wait = waitTag(v)
	}
}

// personWait is the wait of a running task whose agent shows a dialog or a prompt only a person can answer, with the
// screen's last lines. A task whose events cannot be read shows none.
func (s *server) personWait(ctx context.Context, t domain.Task) *waitView {
	if t.State != domain.Running {
		return nil
	}
	screen, held, err := task.CurrentBlock(ctx, s.deps.Tasks, t.ID)
	if err != nil || !held {
		return nil
	}
	mine, whom := s.promptFor(ctx, t)
	head, more := promptWords(t.Harness)
	if whom != "" {
		head, more = agentOr(t.Harness, "The agent")+" is waiting for "+whom+" to answer in the terminal.",
			"Messages for "+agentOr(t.Harness, "the agent")+" wait until then."
	}
	v := waitOf(domain.WaitPerson, "Waiting for a reply in the terminal.", head, more)
	v = v.saying(personWaitText)
	v.Screen, v.Mine, v.Others = screen, mine, whom != ""
	return v
}

// promptFor tells whether t's terminal prompt reaches the viewer, and otherwise whom it waits for: the person who started
// it, or someone watching its repository when an event started it and someone does. It waits for nobody named when
// nobody can be told of it.
func (s *server) promptFor(ctx context.Context, t domain.Task) (mine bool, whom string) {
	me, watches := personOf(ctx), s.watches(ctx)
	if _, mine = domain.PromptReach(t, me, watches[me]); mine {
		return true, ""
	}
	switch {
	case startedByPerson(t):
		return false, s.namesOf(ctx, t.StartedBy).label(t.StartedBy)
	case t.StartedBy.Kind() == domain.PersonEvent && domain.CanBeTold(t, domain.Audience{Watches: watches}):
		return false, "someone watching " + t.Repo.Name()
	}
	return false, ""
}

// watches is who watches what, none when it cannot be read.
func (s *server) watches(ctx context.Context) map[domain.Person]domain.Watches {
	if s.deps.Notify == nil {
		return nil
	}
	w, err := s.deps.Notify.Watches(ctx)
	if err != nil {
		return nil
	}
	return w
}

// startedByPerson tells a task a person started, whom its terminal prompt waits for.
func startedByPerson(t domain.Task) bool {
	k := t.StartedBy.Kind()
	return t.StartedBy != "" && k != domain.PersonEvent && k != domain.PersonService
}

// promptWords are what a prompt only a person can answer says: who needs them, and what to do.
func promptWords(harness string) (head, more string) {
	return agentOr(harness, "The agent") + " needs you.",
		"It shows a question only a person can answer. Reply in the terminal. Messages for " + agentOr(harness, "the agent") + " wait until then."
}

// personWaitText is the needs_person wait as the task JSON's waiting_for.text says it, which stays as it was when the
// page's words changed.
const personWaitText = "The agent needs you. It shows a question only a person can answer. Reply in the terminal; messages for the agent wait until then."

// groupWaiting draws a running task that a wait holds back with the waiting ring.
const groupWaiting = domain.StateGroup("waiting")

// markHeld shows a running task that a wait holds back as waiting: its icon, its state and its running part.
func (v *runView) markHeld() {
	v.Row.Group, v.Facts.State = groupWaiting, "Waiting"
	for i, p := range v.Parts {
		if p.Mark == domain.GroupRunning {
			v.Parts[i].Mark, v.Parts[i].Head = groupWaiting, cmp.Or(v.Tag, p.Head)
		}
	}
}

// promptWhy says why a terminal prompt reached the person: they started its task, or they watch its repository or
// saved task.
func promptWhy(it domain.InboxItem) string {
	if it.Watch == (domain.Watch{}) {
		return it.Why
	}
	return "You watch " + watchPick{Scope: it.Watch.Scope, Name: "this repository"}.noun()
}

// promptsOf are the running tasks among tasks that reach me whose agent waits at a terminal prompt, with when it
// came. A task whose events cannot be read has none.
func (s *server) promptsOf(ctx context.Context, tasks []domain.Task, me domain.Person, w domain.Watches) map[domain.TaskID]time.Time {
	out := map[domain.TaskID]time.Time{}
	for _, t := range tasks {
		if _, reaches := domain.PromptReach(t, me, w); t.State != domain.Running || !reaches || s.deps.Tasks == nil {
			continue
		}
		if at, held, err := task.HeldSince(ctx, s.deps.Tasks, t.ID); err == nil && held {
			out[t.ID] = at
		}
	}
	return out
}

// holdsTask tells the items that hold a running task back for the person.
func holdsTask(k domain.InboxKind) bool { return k == domain.InboxBlocked || k == domain.InboxPrompt }

// fillHeld sets the card of what holds a running task back for the person: refused requests, or a terminal prompt
// only a person can answer, which the task page answers.
func (s *server) fillHeld(ctx context.Context, c *inboxCard, it domain.InboxItem) {
	if it.Kind == domain.InboxPrompt {
		c.Head, c.Body = promptWords(it.Task.Harness)
		c.Source, c.Open, c.Href = "", "Answer in the terminal", c.Href+"/agent"
		if s.deps.Tasks != nil {
			c.Screen, _, _ = task.CurrentBlock(ctx, s.deps.Tasks, it.Task.ID)
		}
		return
	}
	fillBlocked(ctx, c, it, s.orgRules(ctx), s.makesBox(ctx, it.Task))
}
