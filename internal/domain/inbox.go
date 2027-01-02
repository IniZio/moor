package domain

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// InboxKind is what waits on a person: an agent's question, a proposed change, refused requests, their own task's
// agent at a terminal prompt, or their own task that ended.
type InboxKind string

const (
	InboxQuestion InboxKind = "question"
	InboxProposal InboxKind = "proposal"
	InboxDone     InboxKind = "done"
	InboxFailed   InboxKind = "failed"
	InboxBlocked  InboxKind = "blocked"
	// InboxPrompt is a running task whose agent waits at a terminal prompt only a person can answer.
	InboxPrompt InboxKind = "prompt"
	// InboxDecided is a host's refused requests that someone decided, which only Done lists.
	InboxDecided InboxKind = "decided"
	// InboxPrepare is a repository whose Prepare failed, for each person who can press Prepare now on it. It goes once a
	// later Prepare is under way or ready.
	InboxPrepare InboxKind = "prepare"
)

// InboxItem is one thing in a person's Inbox: one ask, or one ended task. It waits while DoneAt is zero, and is done
// from DoneAt on: when the person answered or decided the ask, or opened the task after it ended.
type InboxItem struct {
	Kind InboxKind
	Task Task
	// Ask is the question or proposal, and nil for an ended task.
	Ask *Ask
	// Blocked and Tasks of a blocked item are newest refusal first; Task is the first of Tasks. Each task is running,
	// as an ended task waits on nobody.
	Blocked []BlockedRequest
	Tasks   []Task
	// At is when the ask was made or the task ended; Why is the reason it reached the person, in plain words.
	At     time.Time
	Why    string
	Watch  Watch
	DoneAt time.Time
	// Prepare is the failed state of an InboxPrepare item, whose Task is the Prepare task that made it.
	Prepare *WarmRow
	// Box is the held Box of a blocked or decided item refused while no task worked in it, whose Task is then the zero Task.
	Box *Box
}

func (i InboxItem) Done() bool { return !i.DoneAt.IsZero() }

func (i InboxItem) On() []Task {
	if i.Box != nil {
		return nil
	}
	if len(i.Tasks) > 0 {
		return i.Tasks
	}
	return []Task{i.Task}
}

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
	// Decided are the refused requests decided since the window, and DecidedTasks their tasks, which Tasks may lack as
	// a task whose requests were decided is no reason for the Inbox to list it.
	Decided      []BlockedRequest
	DecidedTasks []Task
	// Boxes are the person's held Boxes that Blocked and Decided name.
	Boxes []Box
}

// InboxInput is what an Inbox reads: the tasks and asks that may hold something for Me, the time Me last opened each
// task, and Since, where Done starts.
type InboxInput struct {
	Me      Person
	Tasks   []Task
	Asks    []Ask
	Blocked []BlockedRequest
	// Decided and DecidedTasks are the requests someone decided and their tasks, for Done.
	Decided      []BlockedRequest
	DecidedTasks []Task
	Seen         map[TaskID]time.Time
	// Prompts are the running tasks whose agent waits at a terminal prompt, with when it came.
	Prompts map[TaskID]time.Time
	Aud     Audience
	// Prepares are the failed Prepares of the repositories Me can press Prepare now on.
	Prepares []PrepareFailure
	// Boxes are held Boxes whose refusals, recorded on the Box as no task worked in it, reach their maker alone.
	Boxes []Box
	// Now ends a repository spec proposal that expired.
	Now   time.Time
	Since time.Time
}

// Inbox is the items that wait on a person, those needing them before ended tasks and each newest first, and those they have dealt with, latest first.
type Inbox struct{ Waiting, Done []InboxItem }

// InboxOf lists what waits on Me: each open ask to Me, each proposal to Me until it is decided or, for a change of the
// home, until its task is opened, each running task of Me's while its agent waits at a terminal prompt, and each ended
// task of Me's until Me opens it. Done holds the asks Me answered and
// the ended tasks Me opened since Since.
func InboxOf(in InboxInput) Inbox {
	tasks := map[TaskID]Task{}
	for _, t := range in.Tasks {
		tasks[t.ID] = t
	}
	var out Inbox
	for i := range in.Asks {
		t, ok := tasks[in.Asks[i].Task]
		if in.Asks[i].Taskless() {
			t, ok = in.Aud.standIn(in.Asks[i]), true
		}
		if ok {
			out.add(in.askItem(t, &in.Asks[i]))
		}
	}
	for _, t := range in.Tasks {
		out.add(in.endOf(t))
		out.add(in.promptOf(t))
	}
	out.Waiting = append(out.Waiting, in.blockedItems(tasks)...)
	out.Waiting = append(out.Waiting, in.boxBlockedItems()...)
	out.Waiting = append(out.Waiting, in.prepareItems(out.Waiting)...)
	out.Done = append(out.Done, in.decidedItems()...)
	slices.SortStableFunc(out.Waiting, waitingFirst)
	slices.SortStableFunc(out.Done, func(x, y InboxItem) int { return y.DoneAt.Compare(x.DoneAt) })
	return out
}

// waitingFirst orders Waiting: what is blocked on the person first, then the ended tasks, each newest first.
func waitingFirst(x, y InboxItem) int {
	if x.Ended() != y.Ended() {
		if x.Ended() {
			return 1
		}
		return -1
	}
	return y.At.Compare(x.At)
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

// standIn stands for the task of a proposal with none: its saved task, on no repository, under the name a task started
// from it now carries, so its watchers are told as they are of its tasks. The settings have none, so no watch of a saved
// task reaches their proposal.
func (aud Audience) standIn(a Ask) Task {
	if a.Spec.Kind() == SettingsKind {
		return Task{}
	}
	name := SavedName(a.Spec.File)
	if aud.SpecNameOf != nil {
		name = cmp.Or(aud.SpecNameOf(a.Spec.File), name)
	}
	return Task{Spec: &Spec{Name: name, File: a.Spec.File}}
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
	case a.Answered && a.By == in.Me && !at.Before(in.Since):
		return InboxItem{Kind: kind, Task: t, Ask: a, At: a.Created, DoneAt: at}, true
	}
	return InboxItem{}, false
}

// promptOf is t as an item while its agent waits at a terminal prompt that reaches Me, which goes once the agent
// leaves the prompt or the task stops running.
func (in InboxInput) promptOf(t Task) (InboxItem, bool) {
	at, held := in.Prompts[t.ID]
	r, reaches := PromptReach(t, in.Me, in.Aud.Watches[in.Me])
	if !held || t.State != Running || !reaches {
		return InboxItem{}, false
	}
	return InboxItem{Kind: InboxPrompt, Task: t, At: at, Why: youWhy(r), Watch: r.Watch}, true
}

// PrepareFailure is the newest failed state of a repository whose machines have none ready or under way, and the Prepare
// task that made it.
type PrepareFailure struct {
	Task Task
	Row  WarmRow
}

// prepareItems lists each failed Prepare as an item, except one whose task already waits for Me as an ended task.
func (in InboxInput) prepareItems(listed []InboxItem) []InboxItem {
	var out []InboxItem
	for i := range in.Prepares {
		p := &in.Prepares[i]
		if slices.ContainsFunc(listed, func(it InboxItem) bool { return it.Ended() && it.Task.ID == p.Task.ID }) {
			continue
		}
		out = append(out, InboxItem{Kind: InboxPrepare, Task: p.Task, Prepare: &p.Row, At: p.Row.Ended(), Why: "You can push to " + string(p.Task.Repo.Path)})
	}
	return out
}

// blockedKey is the scope of a blocked item: a repository and the spec its tasks run from, or the one task with none.
type blockedKey struct {
	repo Repo
	spec string
	task TaskID
}

// blockedItems groups the open requests of running tasks that reach Me by scope, so a person decides a saved task's
// hosts once for all its runs. One last refused before Since is let go.
func (in InboxInput) blockedItems(tasks map[TaskID]Task) []InboxItem {
	open := slices.Clone(in.Blocked)
	slices.SortStableFunc(open, func(x, y BlockedRequest) int { return y.LastAt.Compare(x.LastAt) })
	at := map[blockedKey]int{}
	var out []InboxItem
	for _, b := range open {
		t, ok := tasks[b.Task]
		if !ok || t.Ended() || !b.Reviewable() || b.LastAt.Before(in.Since) {
			continue
		}
		r, reaches := in.blockedReach(t)
		if !reaches {
			continue
		}
		k := blockedKeyOf(t)
		i, seen := at[k]
		if !seen {
			i, at[k] = len(out), len(out)
			out = append(out, InboxItem{Kind: InboxBlocked, Task: t, At: b.LastAt, Why: youWhy(r), Watch: r.Watch})
		}
		it := &out[i]
		it.Blocked = append(it.Blocked, b)
		if !slices.ContainsFunc(it.Tasks, func(x Task) bool { return x.ID == t.ID }) {
			it.Tasks = append(it.Tasks, t)
		}
	}
	return out
}

// boxBlockedItems is an item for each held Box of Me's whose proxy refused requests nobody decided that a line of the
// Box may allow, newest refusal first. One last refused before Since is let go.
func (in InboxInput) boxBlockedItems() []InboxItem {
	var out []InboxItem
	for i := range in.Boxes {
		b := &in.Boxes[i]
		if !in.holds(*b) {
			continue
		}
		if open := in.openOn(b.Key); len(open) > 0 {
			out = append(out, InboxItem{Kind: InboxBlocked, Box: b, Blocked: open, At: open[0].LastAt, Why: "You made this Box"})
		}
	}
	return out
}

// holds is whether b is a Box of Me's that is not deleted.
func (in InboxInput) holds(b Box) bool { return b.Owner == in.Me && b.State != HeldBoxDeleted }

func (in InboxInput) openOn(key TaskID) []BlockedRequest {
	var open []BlockedRequest
	for _, r := range in.Blocked {
		if r.Task == key && r.Decision == Undecided && r.AllowsForBox() && !r.LastAt.Before(in.Since) {
			open = append(open, r)
		}
	}
	slices.SortStableFunc(open, func(x, y BlockedRequest) int { return y.LastAt.Compare(x.LastAt) })
	return open
}

// decidedItems groups the decided requests that reach Me by host and decision, so Done lists one row for what a
// decision settled on a host, however many requests or runs of a saved task it covered.
func (in InboxInput) decidedItems() []InboxItem {
	tasks := map[TaskID]Task{}
	for _, t := range in.DecidedTasks {
		tasks[t.ID] = t
	}
	type decision struct {
		scope blockedKey
		host  string
		port  int
		what  Decision
		by    string
		at    time.Time
	}
	at := map[decision]int{}
	var out []InboxItem
	for _, b := range in.Decided {
		if b.Decision == Undecided || b.DecidedAt.Before(in.Since) {
			continue
		}
		it, scope, ok := in.refusedIn(tasks, b.Task)
		if !ok {
			continue
		}
		k := decision{scope, b.Host, b.Port, b.Decision, b.DecidedBy, b.DecidedAt}
		i, seen := at[k]
		if !seen {
			i, at[k] = len(out), len(out)
			it.Kind, it.At, it.DoneAt = InboxDecided, b.LastAt, b.DecidedAt
			out = append(out, it)
		}
		out[i].Blocked = append(out[i].Blocked, b)
	}
	return out
}

// refusedIn is an item on what key names, with its scope: a task whose refusals reach Me, or a held Box of Me's. It is
// false for one that is gone.
func (in InboxInput) refusedIn(tasks map[TaskID]Task, key TaskID) (InboxItem, blockedKey, bool) {
	if t, ok := tasks[key]; ok {
		_, reaches := in.blockedReach(t)
		return InboxItem{Task: t}, blockedKeyOf(t), reaches
	}
	i := slices.IndexFunc(in.Boxes, func(b Box) bool { return b.Key == key && in.holds(b) })
	if i < 0 {
		return InboxItem{}, blockedKey{}, false
	}
	return InboxItem{Box: &in.Boxes[i]}, blockedKey{task: key}, true
}

func (in InboxInput) blockedReach(t Task) (Recipient, bool) {
	to := in.Aud.BlockedTo(t)
	i := slices.IndexFunc(to, func(r Recipient) bool { return r.Person == in.Me })
	if i < 0 {
		return Recipient{}, false
	}
	return to[i], true
}

func blockedKeyOf(t Task) blockedKey {
	if t.Spec != nil {
		return blockedKey{repo: t.Repo, spec: t.Spec.File}
	}
	return blockedKey{repo: t.Repo, task: t.ID}
}

// Hosts are a blocked item's requests by host and port, newest refusal first, each host's entries newest first.
func (i InboxItem) Hosts() []BlockedHost {
	hosts := BlockedHosts(i.Blocked)
	slices.SortStableFunc(hosts, func(a, b BlockedHost) int { return b.LastAt.Compare(a.LastAt) })
	return hosts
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
	case strings.HasPrefix(r.Why, "saved "):
		return "You saved " + strings.TrimPrefix(r.Why, "saved ")
	case strings.HasPrefix(r.Why, "push on "):
		return "You can push to " + strings.TrimPrefix(r.Why, "push on ")
	}
	return r.Why
}
