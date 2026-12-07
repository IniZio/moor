package domain

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// InboxKind is what waits on a person: an agent's question, a proposed change, refused requests, or their own task that ended.
type InboxKind string

const (
	InboxQuestion InboxKind = "question"
	InboxProposal InboxKind = "proposal"
	InboxDone     InboxKind = "done"
	InboxFailed   InboxKind = "failed"
	InboxBlocked  InboxKind = "blocked"
)

// InboxItem is one thing in a person's Inbox: one ask, or one ended task. It waits while DoneAt is zero, and is done
// from DoneAt on: when the person answered or decided the ask, or opened the task after it ended.
type InboxItem struct {
	Kind InboxKind
	Task Task
	// Ask is the question or proposal, and nil for an ended task.
	Ask     *Ask
	Blocked []BlockedRequest
	// At is when the ask was made or the task ended; Why is the reason it reached the person, in plain words.
	At     time.Time
	Why    string
	Watch  Watch
	DoneAt time.Time
}

func (i InboxItem) Done() bool { return !i.DoneAt.IsZero() }

// Ended is whether the item is a task that ended, which only opening the task settles.
func (i InboxItem) Ended() bool { return i.Kind == InboxDone || i.Kind == InboxFailed }

// Notices lists the tasks of the waiting items that only marking the task seen settles: the ended tasks, not the asks or blocked requests.
func (b Inbox) Notices() []TaskID {
	var ids []TaskID
	for _, it := range b.Waiting {
		if it.Ended() {
			ids = append(ids, it.Task.ID)
		}
	}
	return ids
}

// InboxRead is what the store holds that may be an item for one person.
type InboxRead struct {
	Tasks   []Task
	Asks    []Ask
	Blocked []BlockedRequest
}

// InboxInput is what an Inbox reads: the tasks and asks that may hold something for Me, the time Me last opened each
// task, and Since, where Done starts.
type InboxInput struct {
	Me      Person
	Tasks   []Task
	Asks    []Ask
	Blocked []BlockedRequest
	Seen    map[TaskID]time.Time
	Aud     Audience
	// Now ends a repository spec proposal that expired.
	Now   time.Time
	Since time.Time
}

// Inbox is the items that wait on a person, newest first, and those they have dealt with, latest first.
type Inbox struct{ Waiting, Done []InboxItem }

// InboxOf lists what waits on Me: each open ask to Me, each proposal to Me until it is decided or, for a change of the
// home, until its task is opened, and each ended task of Me's until Me opens it. Done holds the asks Me answered and
// the ended tasks Me opened since Since.
func InboxOf(in InboxInput) Inbox {
	tasks := map[TaskID]Task{}
	for _, t := range in.Tasks {
		tasks[t.ID] = t
	}
	var out Inbox
	for i := range in.Asks {
		if t, ok := tasks[in.Asks[i].Task]; ok {
			out.add(in.askItem(t, &in.Asks[i]))
		}
	}
	for _, t := range in.Tasks {
		out.add(in.endOf(t))
		out.add(in.blockedOf(t))
	}
	slices.SortStableFunc(out.Waiting, func(x, y InboxItem) int { return y.At.Compare(x.At) })
	slices.SortStableFunc(out.Done, func(x, y InboxItem) int { return y.DoneAt.Compare(x.DoneAt) })
	return out
}

func (out *Inbox) add(it InboxItem, ok bool) {
	switch {
	case !ok:
	case it.Done():
		out.Done = append(out.Done, it)
	default:
		out.Waiting = append(out.Waiting, it)
	}
}

// askItem is ask a of t as an item: waiting while it holds something for Me, done once Me answered it.
func (in InboxInput) askItem(t Task, a *Ask) (InboxItem, bool) {
	kind := InboxProposal
	if a.Kind == AskQuestion {
		kind = InboxQuestion
	}
	d := in.Aud.AskTo(t, *a)
	at := cmp.Or(a.AnsweredAt, a.Created)
	switch {
	case in.counts(t, *a) && d.Names(in.Me):
		r := recipientOf(d, in.Me)
		return InboxItem{Kind: kind, Task: t, Ask: a, At: a.Created, Why: youWhy(r), Watch: r.Watch}, true
	case a.Answered && a.By == in.Me && a.Answer != StaleAnswer && !at.Before(in.Since):
		return InboxItem{Kind: kind, Task: t, Ask: a, At: a.Created, DoneAt: at}, true
	}
	return InboxItem{}, false
}

// blockedOf is the item of t's requests that wait for review, if they reach Me. One last refused before Since is let go.
func (in InboxInput) blockedOf(t Task) (InboxItem, bool) {
	var open []BlockedRequest
	for _, b := range in.Blocked {
		if b.Task == t.ID && b.Reviewable() && !b.LastAt.Before(in.Since) {
			open = append(open, b)
		}
	}
	to := in.Aud.BlockedTo(t)
	i := slices.IndexFunc(to, func(r Recipient) bool { return r.Person == in.Me })
	if len(open) == 0 || i < 0 {
		return InboxItem{}, false
	}
	slices.SortStableFunc(open, func(x, y BlockedRequest) int { return x.FirstAt.Compare(y.FirstAt) })
	r := to[i]
	it := InboxItem{Kind: InboxBlocked, Task: t, Blocked: open, Why: youWhy(r), Watch: r.Watch}
	for _, b := range open {
		if b.LastAt.After(it.At) {
			it.At = b.LastAt
		}
	}
	return it, true
}

// endOf is the ended task of Me's as an item: waiting until Me opens the task after it ended, then done.
func (in InboxInput) endOf(t Task) (InboxItem, bool) {
	if !t.Ended() || !slices.Contains(in.Aud.Involved(t), in.Me) {
		return InboxItem{}, false
	}
	why := "You started this task"
	if t.StartedBy != in.Me {
		why = "You wrote its pull request"
	}
	kind := InboxDone
	if t.State != Done {
		kind = InboxFailed
	}
	it := InboxItem{Kind: kind, Task: t, At: t.EndedAt, Why: why}
	seen := in.Seen[t.ID]
	switch {
	case t.EndedAt.After(seen):
	case !seen.Before(in.Since):
		it.DoneAt = seen
	default:
		return InboxItem{}, false
	}
	return it, true
}

// counts tells whether the Inbox lists ask a of t as waiting: a spec proposal until it is decided or expires, another
// ask while it is open, and a change of the home proposed since t was last opened.
func (in InboxInput) counts(t Task, a Ask) bool {
	if a.Spec != nil {
		return !a.Answered && !a.Expired(in.Now)
	}
	return a.Open() || (a.Kind == AskPropose && a.Created.After(in.Seen[t.ID]))
}

func recipientOf(d AskReach, p Person) Recipient {
	i := slices.IndexFunc(d.To, func(r Recipient) bool { return r.Person == p })
	if i < 0 {
		return Recipient{}
	}
	return d.To[i]
}

// youWhy words a recipient's reason as the person it reached would read it.
func youWhy(r Recipient) string {
	switch {
	case r.Watch != Watch{}:
		return "You watch " + r.Watch.Name
	case r.Why == "started it":
		return "You started this task"
	case r.Why == "named in it":
		return "The agent named you"
	case r.Why == "wrote its pull request":
		return "You wrote its pull request"
	case strings.HasPrefix(r.Why, "push on "):
		return "You can push to " + strings.TrimPrefix(r.Why, "push on ")
	}
	return r.Why
}
