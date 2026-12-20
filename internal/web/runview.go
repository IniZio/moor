package web

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// factsView is how the task started and what it checked out, for the quiet line and Details.
type factsView struct {
	By, Ago string
	Detail  string
	// DetailURL links Detail, which only an event's source gives.
	DetailURL string
	State     string
	Dur       string
	Ref       string
	Commit    string
	// Failed is git's reason the run repository's checkout failed.
	Failed string
	// NoTree is a per-repository task whose start record gives the run repository no tree, so none is checked out.
	NoTree bool
	// Harness is the launcher that ran, or runs, the task, and Key whose agent key it calls with, empty for none.
	Harness, Key string
}

// agentHint is what the Re-run input shows when empty: the agent that ran the task, or the word agent without one.
func (f factsView) agentHint() string {
	if f.Harness == "" {
		return "agent"
	}
	return f.Harness
}

type resultView struct {
	Name string
	Line string
	At   string
	URL  string
	// Own says URL is a result page the portal serves itself, which the Result tab frames.
	Own bool
	// Summary is the summary drawn as HTML by summaryHTML, and is empty when the version has none.
	Summary string
}

type versionView struct {
	Name string
	URL  string
	At   string
	Note string
	// Withdrawn draws the name struck through, with no link, and Note says by which version and why.
	Withdrawn bool
}

type answerView struct {
	Text string
	At   string
	// URL is the posted comment on its forge, and is empty when the source gives none.
	URL string
}

// runView is everything the Run page draws, built from the task row and its event rows alone.
type runView struct {
	Page    page
	Row     rowView
	Actions actionsView
	// Locked stands where the actions and the typing would be, for a person who may read the task but not change it.
	Locked  string
	Active  string
	Parts   []partView
	Facts   factsView
	Fail    *failView
	Result  *resultView
	Waiting bool
	// Live says the task has not ended, so a result page may still be published.
	Live bool
	// NotStarted says the task is queued or starting: it has no desk, so no agent or Box to reach yet.
	NotStarted bool
	// AgentRuns says the agent has its prompt or has done something, so the status line may say it works.
	AgentRuns bool
	// Queued says no machine took the task yet.
	Queued bool
	// Asking says the agent waits for a person's answer, which the head and the Agent part show with a pause mark.
	Asking  bool
	Earlier []versionView
	Answer  *answerView
	Slack   *answerView
	Blocked blockedView
	HasSpec bool
	SpecRef string
	// SpecURL is the spec file in the organisation's home at the commit the task used, and is empty when there is no page for it.
	SpecURL string
	// SettingsHref opens Settings with History at the version the task ran under, or plain Settings when it told none.
	SettingsHref string
	// AtCommit is the short home commit the spec was read at, after the spec's name, and is empty without one.
	AtCommit string
	LastSeq  int64
	// Subject names what an event is about, such as "pull request #90", and is empty without an event.
	Subject string
	// Offline says the task's machine is offline, and is empty while it is not.
	Offline string
	// WaitsFor says what a waiting task waits for, and is nil when it is not waiting or nothing holds it back.
	WaitsFor *waitView
	// Containers is the line that says how long a finished task's containers are kept, or that they are removed.
	// ContainersGone says they are removed.
	Containers     string
	ContainersGone bool
	// BoxLine is the sentence of the status line about the Box, such as "Its Box is kept until 19 Dec 07:54.", empty when
	// the task has none to say.
	BoxLine string
	// Pane is the pane a narrow page shows: the conversation or the stage.
	Pane string
	// Ended says how a done task ended when its last answer was in the session, and is empty otherwise.
	Ended string
	// Stop is why a stopped task stopped, StopAt the clock time it did, and ReplacedBy the task that replaced it, empty
	// when none is known. replacedRev is the revision of that task, which the page finds it by.
	Stop        stopCause
	StopAt      string
	ReplacedBy  string
	replacedRev domain.Revision
	// Boxes are what Agent shows of the task's Boxes, none when it never started one.
	Boxes []boxView
	// ShellBoxes are the task's Boxes the Box tab lists, in the order the agent first started each, and AskedBox the one
	// the page's address picks, empty for the default.
	ShellBoxes []domain.NamedBox
	AskedBox   string
	Produced   producedView
	Message    messageView
	Tag        string
	// Asks are the agent's asks, oldest first; Lock is nil for a task that started before locks.
	Asks []askView
	Lock *lockView
	// HeldOuts are the held-out runs of the home changes this task proposed, newest first.
	HeldOuts []heldView
	Watch    *watchPick
	// Thread is the conversation: the prompt first, then what the task's rows say.
	Thread thread
}

// offlineNote tells a person what ends the wait of a live task whose machine is offline.
func offlineNote(t domain.Task, m domain.Machine, now time.Time) string {
	if (t.State != domain.Starting && t.State != domain.Running) || m.State(now) != domain.MachineOffline {
		return ""
	}
	note := "Machine " + displayName(m) + " is offline"
	if !m.HeardAt.IsZero() {
		note += " since " + when(m.HeardAt)
	}
	return note + ". The task carries on when it returns, or fails at its time limit."
}

// containersLine says what the portal does with a done or failed task's containers: they are kept until a time so
// the person can steer it, or they are gone and only a new run goes on. newer says a newer run of the same work
// exists, and box is the phase of the task's latest Box note, which a kept done task's line leads with. A task still
// running, or with no end to its window, gets no line.
func containersLine(t domain.Task, newer bool, now time.Time, box domain.BoxState) string {
	until := t.KeptUntil(newer)
	switch {
	case !t.Ended() || until.IsZero():
		return ""
	case containersGone(t, newer, now):
		return "Containers removed " + when(until) + ". Re-run to continue."
	}
	kept := "Containers kept until " + when(until) + " for follow-up."
	switch {
	case t.State != domain.Done:
		return kept
	case box == domain.BoxStopped:
		return "Box stopped. It starts again when you send a message. " + kept
	}
	return kept
}

// containersGone says an ended task's containers were removed at the end of its window.
func containersGone(t domain.Task, newer bool, now time.Time) bool {
	return t.Ended() && !t.KeptUntil(newer).IsZero() && !t.Kept(now, newer)
}

func atCommit(c domain.Commit) string {
	if c == "" {
		return ""
	}
	return " at " + c.Short()
}

func repoLine(v runView) string {
	if v.Subject == "" {
		return v.Row.Repo
	}
	return v.Row.Repo + ", " + v.Subject
}

// part finds the part a page shows, if the task has reached it.
func (v runView) part(key string) (partView, bool) {
	for _, p := range v.Parts {
		if p.Key == key {
			return p, true
		}
	}
	return partView{}, false
}

func (v runView) has(key string) bool {
	_, ok := v.part(key)
	return ok
}

func (v runView) partOf(key string) partView {
	p, _ := v.part(key)
	return p
}

// buildRun draws the Run page of a task from its row and the event rows in seq order. now is the instant that
// a part still running counts up to.
func buildRun(t domain.Task, rows []domain.EventRow, now time.Time) runView {
	return buildRunWith(t, rows, now, runLinks{})
}

// runLinks are the addresses only a forge's adapter can make. A page built without them names what it would link.
type runLinks struct {
	// answer is the posted comment of a delivery, and gives nothing when the source cannot link it.
	answer func(domain.DeliveredData) string
	names  personNames
	// viewer is who reads the page, whose own lines in the conversation show no name.
	viewer domain.Person
	// files is the address a file of a version is read from; nil when the portal serves none.
	files func(version int, path string) string
	// public is the portal's public URL, under which its own result pages are published; empty when it has none.
	public string
}

func buildRunWith(t domain.Task, rows []domain.EventRow, now time.Time, links runLinks) runView {
	tl := readTimeline(t, rows)
	tl.names = links.names
	if links.answer != nil {
		for i := range tl.delivered {
			tl.delivered[i].url = links.answer(tl.delivered[i].DeliveredData)
		}
	}
	v := runView{
		Row:     rowOf(domain.TaskListing{Task: t}, now, links.names),
		Actions: actionsOf(t),
		Parts:   partsOf(t, tl, now),
		Facts:   factsOf(t, tl, now),
		HasSpec: t.Spec != nil,

		SettingsHref: settingsHref(tl),
	}
	if t.Spec != nil {
		v.SpecRef = t.Spec.File
		v.AtCommit = atCommit(t.HomeCommit)
	}
	if n := len(rows); n > 0 {
		v.LastSeq = rows[n-1].Seq
	}
	v.Thread = threadFor(t, rows, v.Facts.By, links.names, links.viewer)
	v.Fail = failOf(t, tl)
	v.Actions.Repost = unposted(t, tl)
	v.Produced = producedOf(t, rows)
	v.Result, v.Earlier = resultOf(t, tl, links.files, links.public)
	v.Live, v.NotStarted = t.State.Live(), notStarted(t.State)
	_, prompted := tl.notes[domain.PhasePrompt]
	v.AgentRuns = !v.NotStarted && (prompted || v.Thread.Agent)
	v.Queued = t.State == domain.Queued
	v.Asking = t.State == domain.Waiting
	v.Waiting = v.Result == nil && t.State.Live() && t.State != domain.Queued && !v.Asking
	v.Answer = answerOf(tl, v.Actions.Repost)
	v.Slack = slackOf(tl)
	if v.has(partAgent) {
		v.Boxes = boxViews(rows, tl, v.partOf(partAgent).Mark, now)
	}
	v.markStop(t, tl)
	if r := tl.endReason; t.State == domain.Done && (r == domain.ReasonAnsweredInSession || r == domain.ReasonIdleDone) {
		v.Ended = strings.ToUpper(r[:1]) + r[1:] + "."
	}
	return v
}

func unposted(t domain.Task, tl *timeline) bool {
	return t.State == domain.Failed && tl.endedIn == partAnswer
}

func factsOf(t domain.Task, tl *timeline, now time.Time) factsView {
	f := factsView{State: stateLabel(t), Dur: lasted(t.CreatedAt, endOf(t, now)), By: startedBy(t, tl.names), Ago: ago(now, t.CreatedAt), Detail: startedDetail(t), Harness: t.Harness}
	f.NoTree = t.Layout() == domain.LayoutPerRepo && !t.Lock.TreeOf(t.Repo)
	if c, ok := tl.checkouts[t.Layout().Dir(t.Repo)]; ok {
		f.Ref, f.Commit, f.Failed = c.ref, c.commit, c.failed
	} else if t.Commit != "" {
		f.Commit = string(t.Commit)
	}
	return f
}

// startedBy names who started the task. A task an event started says which kind.
func startedBy(t domain.Task, n personNames) string {
	if source, ok := t.StartedBy.Event(); ok {
		return "a " + string(source) + " event"
	}
	return n.label(t.StartedBy)
}

func startedDetail(t domain.Task) string {
	switch {
	case t.Spec == nil:
		return "from a prompt"
	case t.Event != nil && t.Event.Source == "schedule":
		return string(t.Spec.Name)
	case t.StartedBy.Kind() == domain.PersonEvent:
		return string(t.Spec.Name) + ", " + string(t.Event.Group)
	}
	return "Run of " + string(t.Spec.Name)
}

// resultOf reads the newest version as the result, and the others as the earlier versions, newest first.
func resultOf(t domain.Task, tl *timeline, filesOf func(int, string) string, public string) (*resultView, []versionView) {
	n := len(tl.published)
	if n == 0 {
		return nil, nil
	}
	last := tl.published[n-1]
	res := &resultView{Name: "v" + strconv.Itoa(last.Version), Line: last.Line, At: hhmm(last.at), URL: safeURL(last.EntryURL)}
	res.Own = ownResultPage(res.URL, public, t.ID)
	var file func(string) string
	if last.Files && filesOf != nil {
		file = func(p string) string { return filesOf(last.Version, p) }
	}
	if !last.Report || res.URL == "" {
		res.Summary = summaryHTML(last.Summary, res.URL, file)
	}
	withdrawn := withdrawnNotes(tl)
	var earlier []versionView
	for i := n - 2; i >= 0; i-- {
		p := tl.published[i]
		ev := versionView{Name: "v" + strconv.Itoa(p.Version), URL: safeURL(p.EntryURL), At: hhmm(p.at)}
		if tl.reviewBefore(t, p) {
			ev.Note = "before the review"
		}
		if note, ok := withdrawn[p.Version]; ok {
			ev.URL, ev.Note, ev.Withdrawn = "", note, true
		}
		earlier = append(earlier, ev)
	}
	return res, earlier
}

// withdrawnNotes says, for each withdrawn version, which version withdrew it and why. The first withdrawal holds.
func withdrawnNotes(tl *timeline) map[int]string {
	notes := map[int]string{}
	for _, p := range tl.published {
		for _, w := range p.Withdrew {
			if _, seen := notes[w.Version]; !seen {
				notes[w.Version] = "withdrawn by v" + strconv.Itoa(p.Version) + ": " + w.Reason
			}
		}
	}
	return notes
}

// safeURL keeps a result page's address when it is a web address or a path on this site, and gives nothing for
// any other, since an agent chose it and a page must not link a script or a local file.
func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch {
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "":
		return raw
	case u.Scheme == "" && u.Host == "" && strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//"):
		return raw
	}
	return ""
}

// answerOf is the comment the task posted, or one it could not post when repost says so.
func answerOf(tl *timeline, repost bool) *answerView {
	n := len(tl.delivered)
	if n == 0 && repost {
		return &answerView{Text: "Comment on the pull request", At: "not posted"}
	}
	if n == 0 {
		return nil
	}
	d := tl.delivered[n-1]
	verb := "posted"
	if n > 1 {
		verb = "edited"
	}
	return &answerView{Text: "Comment on " + d.Target, At: verb + " " + hhmm(d.at), URL: d.url}
}

// settingsHref opens Settings with History at the version the settings note names, such as "v4, 5 rules".
func settingsHref(tl *timeline) string {
	detail := tl.notes[domain.PhaseSettings].detail
	digits, ok := strings.CutPrefix(detail, "v")
	if ok {
		digits, _, _ = strings.Cut(digits, ",")
		if n, err := strconv.Atoi(digits); err == nil && n > 0 {
			return "/settings/history?version=" + strconv.Itoa(n)
		}
	}
	return "/settings"
}

// quietFacts is what follows the repository in the line under the title.
func quietFacts(v runView) string {
	f := v.Facts
	bits := []string{f.By, f.Ago, f.Dur, f.Harness}
	switch {
	case f.Failed != "" || f.NoTree || f.Commit == "":
	case f.Ref == "":
		bits = append(bits, f.Commit)
	default:
		bits = append(bits, f.Ref+" at "+f.Commit)
	}
	out := ""
	for _, b := range bits {
		if b != "" {
			out += " · " + b
		}
	}
	return out
}

// ledgerRow is one passed step of the ledger, named by its part and place so its row keeps the id its part's tab gives it.
type ledgerRow struct {
	Part  string
	Index int
	Step  stepView
}

// ledgerRows are the steps the task went through, oldest part first: Set up, the Boxes and the agent's own stay, then
// Self-check and Reply. The step under way and those not reached are left out; liveRow is the one under way.
func (v runView) ledgerRows() []ledgerRow {
	live := v.liveRow()
	var out []ledgerRow
	for _, r := range v.rows() {
		pending, agentLive := r.Step.Mark == markPending, r.Part == partAgent && r.Step.live()
		if !pending && !agentLive && (live == nil || !r.same(*live)) {
			out = append(out, r)
		}
	}
	return out
}

// liveRow is the one thing under way: a Box step while the Box comes up, the agent while it works or waits, or else
// the first running step. Nil once the task has ended, or while it waits for a person's answer, which the ask card
// stands in for. Every other step, running or not, stays a row of the ledger.
func (v runView) liveRow() *ledgerRow {
	if !v.Live || v.Asking {
		return nil
	}
	rows := v.rows()
	for _, first := range []func(ledgerRow) bool{
		func(r ledgerRow) bool { return strings.HasPrefix(r.Part, "box-") },
		func(r ledgerRow) bool { return r.Part == partAgent },
		func(ledgerRow) bool { return true },
	} {
		for _, r := range rows {
			if first(r) && r.Step.live() {
				return &r
			}
		}
	}
	return nil
}

// rows is every step in the ledger's order: each part's steps, and for the agent part each Box's steps and then the
// agent's own line.
func (v runView) rows() []ledgerRow {
	var out []ledgerRow
	for _, p := range v.Parts {
		if p.Key != partAgent {
			out = append(out, stepRows(p.Key, p.Steps)...)
			continue
		}
		for _, b := range v.Boxes {
			out = append(out, stepRows("box-"+b.Name, b.Steps)...)
		}
		out = append(out, ledgerRow{Part: partAgent, Step: v.agentStep(p)})
	}
	if r := v.stopRow(); r != nil {
		out = append(out, *r)
	}
	return out
}

func stepRows(part string, steps []stepView) []ledgerRow {
	out := make([]ledgerRow, 0, len(steps))
	for i, s := range steps {
		out = append(out, ledgerRow{Part: part, Index: i, Step: s})
	}
	return out
}

func (r ledgerRow) same(o ledgerRow) bool { return r.Part == o.Part && r.Index == o.Index }

// agentStep is the agent's stay as one ledger line, such as "Agent running for 3m 48s".
func (v runView) agentStep(p partView) stepView {
	return v.stopOnAgent(stepView{Name: "Agent " + p.Head, Mark: p.Mark, At: p.At, Log: []string{"The terminal shows what the agent did."}})
}

// live says the step is under way: running, or held back by a wait.
func (s stepView) live() bool { return s.Mark == domain.GroupRunning || s.Mark == groupWaiting }
