package web

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// thread is the conversation of a task read from its rows. Each turn, from a person's line to the agent's turn-end
// note, keeps its person line and its last message in the open and folds the work between them into one line.
type thread struct {
	Items []threadItem
	Plan  *planView
	// Agent says the agent's own lines or calls are among the rows, so the page has a conversation to show, and a task
	// without them keeps the plain form.
	Agent bool
	// Lead is how many items at the start are the person's lines or the source line, which a plan sits after.
	Lead int
	// Open are the cards of the asks still open, which the page puts last, right above the status line, below any
	// other card.
	Open []threadItem
}

// walk calls f on every item, and on those inside a fold.
func (th thread) walk(f func(threadItem)) { walkItems(slices.Concat(th.Items, th.Open), f) }

func walkItems(items []threadItem, f func(threadItem)) {
	for _, it := range items {
		f(it)
		walkItems(it.Nested, f)
	}
}

// promptLine is the person's first line of a task, which its turn starts with.
type promptLine struct {
	By, Text string
	At       time.Time
	// Review is the review prompt moor sends after the first publish, empty for a task with none.
	Review string
	// Source labels a prompt a saved task or an event started, which the thread shows as a folded line of its own.
	Source string
}

// entry is an item with the time it happened.
type entry struct {
	item threadItem
	at   time.Time
}

// turn is what happened from a person's line to the note that says the agent stopped, the end being zero while it works.
type turn struct {
	start, end time.Time
	entries    []entry
}

func (tn *turn) ended() bool { return !tn.end.IsZero() }

type slot struct {
	tn *turn
	i  int
}

// threadBuilder reads rows into turns. A row naming an id already seen, a line read twice or a call whose status moved,
// takes the place of the first, and a run of calls with nothing between them is one item.
type threadBuilder struct {
	names personNames
	turns []*turn
	tools map[string]slot
	lines map[string]slot
	plan  *planView
	agent bool
	// prompt is the task's prompt as words, which the log tells again once the runner types it.
	prompt, review string
	promptSeen     bool
	// reviewText is the review prompt as the task has it, and viewer is who reads the page, whose own lines show no name.
	reviewText string
	viewer     domain.Person
	// typed and terminal are the person lines not yet paired, by their text: those a person typed here and those the log
	// tells that no typed row matches, in the order they came.
	typed, terminal map[string][]slot
	seenIDs         map[string]bool
	// out are the ids of the held lines that went in, and task is whose thread it is, which words a held line's note.
	out  map[string]bool
	task domain.Task
	// closedAsks are the asks a row says were answered or superseded. An ask not among them is open, and its card closes
	// the thread outside any fold.
	closedAsks map[string]bool
	// reopened says the last note was a reopen, whose person's line follows it and says who started the task again.
	reopened bool
	// mentions are the lines written outside moor by the key of their reply, and unposted why the reply of a key was not
	// posted, until one is: the thread says it under the line.
	mentions map[string]slot
	unposted map[string]string
	// reopen is the newest line that reopened the task, whose note a later note of its saved session changes.
	reopen *reopenLine
}

func threadFor(t domain.Task, rows []domain.EventRow, by string, names personNames, viewer domain.Person) thread {
	var p *promptLine
	if t.Prompt != "" {
		p = &promptLine{By: by, Text: t.Prompt, At: t.CreatedAt, Review: t.ReviewPrompt, Source: sourceLabel(t, names)}
		if viewer != "" && t.StartedBy == viewer {
			p.By = ""
		}
	}
	return threadWith(t, p, rows, names, viewer)
}

// sourceLabel names where a saved task's prompt came from, such as "PR evidence · run by Mia", and is empty for a prompt a
// person typed.
func sourceLabel(t domain.Task, names personNames) string {
	if p, ok := prepareStartOf(t, names); ok || t.Spec == nil {
		return p.source
	}
	name := string(t.Spec.Name)
	if t.Event == nil || t.RunByHand() {
		return name + " · run by " + names.label(t.StartedBy)
	}
	words := string(t.Event.Source)
	if t.Event.Group != "" {
		words += ", " + string(t.Event.Group)
	}
	return name + " · " + words
}

func threadOf(prompt *promptLine, rows []domain.EventRow, names personNames, viewer domain.Person) thread {
	return threadWith(domain.Task{}, prompt, rows, names, viewer)
}

func threadWith(t domain.Task, prompt *promptLine, rows []domain.EventRow, names personNames, viewer domain.Person) thread {
	b := &threadBuilder{viewer: viewer, names: names, tools: map[string]slot{}, lines: map[string]slot{}, typed: map[string][]slot{}, terminal: map[string][]slot{}, seenIDs: map[string]bool{}, out: domain.LinesOut(rows), task: t, closedAsks: map[string]bool{}, mentions: map[string]slot{}, unposted: map[string]string{}}
	if prompt != nil {
		b.prompt, b.review, b.reviewText = wordsOf(prompt.Text), wordsOf(prompt.Review), strings.TrimSpace(prompt.Review)
		first := threadItem{Kind: itemPerson, By: prompt.By, Paras: paragraphs(prompt.Text)}
		if prompt.Source != "" {
			first = threadItem{Kind: itemSource, Line: prompt.Source, Paras: first.Paras}
		}
		b.cur(prompt.At).entries = append(b.cur(prompt.At).entries, entry{first, prompt.At})
	}
	for _, r := range rows {
		b.row(r)
	}
	return b.thread()
}

// cur is the turn under way, or a new one when none is or the last has ended.
func (b *threadBuilder) cur(at time.Time) *turn {
	if n := len(b.turns); n > 0 && !b.turns[n-1].ended() {
		return b.turns[n-1]
	}
	tn := &turn{start: at}
	b.turns = append(b.turns, tn)
	return tn
}

func (b *threadBuilder) add(at time.Time, it threadItem) slot { return b.addIn(b.cur(at), at, it) }

func (b *threadBuilder) addIn(tn *turn, at time.Time, it threadItem) slot {
	tn.entries = append(tn.entries, entry{it, at})
	return slot{tn: tn, i: len(tn.entries) - 1}
}

// turnOf is the turn a row of the agent belongs to. One that carries the time its source gave goes to the ended turn
// that time falls in, since the log can tell a turn's last line after the turn-end note was kept; any other row goes to
// the turn under way.
func (b *threadBuilder) turnOf(at time.Time, sourced bool) *turn {
	if sourced {
		for _, tn := range b.turns {
			if tn.ended() && !at.Before(tn.start) && !at.After(tn.end) {
				return tn
			}
		}
	}
	return b.cur(at)
}

func (b *threadBuilder) row(r domain.EventRow) {
	switch r.Kind {
	case domain.KindMessage:
		b.message(r)
	case domain.KindTool:
		b.tool(r)
	case domain.KindPlan:
		b.planRow(r)
	case domain.KindAsk:
		b.ask(r)
	case domain.KindNote:
		b.note(r)
	case domain.KindState, domain.KindBox, domain.KindHome, domain.KindPublished, domain.KindDelivered,
		domain.KindPolicy, domain.KindError, domain.KindOutput, domain.KindScreenTaken, domain.KindScreenReturned:
	}
}

func (b *threadBuilder) note(r domain.EventRow) {
	var d domain.NoteData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	switch phase, detail := domain.NotePhase(d.Text); phase {
	case domain.PhaseTurn:
		if n := len(b.turns); n > 0 && !b.turns[n-1].ended() {
			b.turns[n-1].end = r.At
		}
	case domain.PhaseReopened:
		b.reopened = true
	case domain.PhaseReplyFailed:
		line, why := domain.ReadReplyFailed(detail)
		b.unposted[domain.ReplyKey(line)] = why
	case domain.PhaseSessionResume, domain.PhaseSessionNotResumed:
		b.sessionNote(phase, detail)
	case domain.PhaseRevived:
		b.add(r.At, threadItem{Kind: itemMoor, Line: strings.ToUpper(detail[:1]) + detail[1:]})
	}
}

func (b *threadBuilder) message(r domain.EventRow) {
	var d domain.MessageData
	if json.Unmarshal(r.Data, &d) != nil || len(paragraphs(d.Text)) == 0 {
		return
	}
	at := r.At
	if !d.At.IsZero() {
		at = d.At
	}
	if d.Role != domain.RoleAgent {
		b.person(d, at)
		return
	}
	b.agent = true
	if d.Source == domain.SourceReply {
		delete(b.unposted, d.ID)
	}
	it := threadItem{Kind: itemAgent, Paras: paragraphs(d.Text), HTML: agentHTML(d.Text)}
	if d.Source == domain.SourceReply && d.Origin != nil {
		it.By, it.ByURL, it.Note = d.Writer(), d.Origin.URL, d.Note
	}
	if s, ok := b.lines[d.ID]; ok && d.ID != "" {
		s.tn.entries[s.i].item = it
		return
	}
	s := b.addIn(b.turnOf(at, !d.At.IsZero()), at, it)
	if d.ID != "" {
		b.lines[d.ID] = s
	}
}

// person shows each line a person said once. A line typed here and the log's copy of it are one line, with the author
// the typed row gives. A line only the log tells was typed in the terminal. The prompt and what moor itself types are
// not lines of a person.
func (b *threadBuilder) person(d domain.MessageData, at time.Time) {
	text := strings.TrimSpace(d.Line())
	item := threadItem{Kind: itemPerson, Paras: paragraphs(d.Text)}
	if d.Source == domain.SourceTranscript {
		b.logLine(d, text, at, item)
		return
	}
	if s, ok := pop(b.terminal, text); ok {
		b.name(&s.tn.entries[s.i].item, d)
		b.mention(d, s)
		return
	}
	b.name(&item, d)
	if d.Held != "" && !b.out[d.ID] {
		item.Note = heldNote(b.task, d.Held)
	}
	by := b.reopening(d, &item)
	s := b.add(at, item)
	b.typed[text] = append(b.typed[text], s)
	b.reopenedAt(by, s)
	b.mention(d, s)
}

// heldNote is the sentence under a person's line that has not gone in: what it waits for, or that it never will.
func heldNote(t domain.Task, waits string) string {
	agent := t.Harness
	if agent == "" {
		agent = "The agent"
	}
	switch {
	case !t.State.Live():
		return "Not sent: the task ended."
	case waits == domain.HeldStart:
		return agent + " has not started yet. Your line goes out once it has."
	}
	return agent + " is not ready for input. Your line goes out once it is."
}

// logLine is a person's line as the agent's log tells it.
func (b *threadBuilder) logLine(d domain.MessageData, text string, at time.Time, item threadItem) {
	if d.ID != "" {
		if b.seenIDs[d.ID] {
			return
		}
		b.seenIDs[d.ID] = true
	}
	if b.review != "" && wordsOf(strings.TrimPrefix(strings.TrimSpace(text), domain.ReviewOpening)) == b.review {
		b.add(at, threadItem{Kind: itemSource, Line: reviewLine, Glyph: "history", Paras: paragraphs(b.reviewText)})
		return
	}
	if d.ByMoor() || b.isPrompt(text) {
		return
	}
	if _, ok := pop(b.typed, text); ok {
		return
	}
	item.By = inTheTerminal
	b.terminal[text] = append(b.terminal[text], b.add(at, item))
}

// reviewLine is the folded line moor's review prompt shows as.
const reviewLine = "Review by moor"

// name puts the writer over the line, and for a comment from outside moor its address, and the id a link to the line lands on.
func (b *threadBuilder) name(it *threadItem, d domain.MessageData) {
	it.By = b.writer(d)
	if d.Origin != nil {
		it.ByURL, it.Anchor = d.Origin.URL, d.ID
	}
}

func (b *threadBuilder) writer(d domain.MessageData) string {
	if d.Origin != nil {
		return d.Writer()
	}
	return b.author(d.By)
}

// author is the name to show above a person's line: nobody for the viewer's own.
func (b *threadBuilder) author(p domain.Person) string {
	if p == "" || p == b.viewer {
		return ""
	}
	return b.names.label(p)
}

// inTheTerminal stands where the author of a line typed straight into the terminal would be.
const inTheTerminal = "In the terminal"

// isPrompt says the text is the task's prompt, which the log tells once, and which the thread already opens with.
func (b *threadBuilder) isPrompt(text string) bool {
	if b.promptSeen || b.prompt == "" || !strings.HasPrefix(wordsOf(text), b.prompt) {
		return false
	}
	b.promptSeen = true
	return true
}

func wordsOf(s string) string { return strings.Join(strings.Fields(s), " ") }

// pop takes the oldest slot waiting under the text.
func pop(m map[string][]slot, text string) (slot, bool) {
	q := m[text]
	if len(q) == 0 {
		return slot{}, false
	}
	m[text] = q[1:]
	return q[0], true
}

func (b *threadBuilder) tool(r domain.EventRow) {
	var d domain.ToolData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	b.agent = true
	if s, ok := b.tools[d.ID]; ok {
		s.tn.entries[s.i].item = toolItem(d)
		return
	}
	at := r.At
	if !d.Started.IsZero() {
		at = d.Started
	}
	b.tools[d.ID] = b.addIn(b.turnOf(at, !d.Started.IsZero()), at, toolItem(d))
}

func (b *threadBuilder) planRow(r domain.EventRow) {
	var d domain.PlanData
	if json.Unmarshal(r.Data, &d) == nil {
		b.plan = planOf(d)
		b.agent = b.agent || b.plan != nil
	}
}

func (b *threadBuilder) ask(r domain.EventRow) {
	var d domain.AskData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	id := strconv.FormatInt(d.Ask, 10)
	switch d.Event {
	case domain.AskCreated:
		b.add(r.At, threadItem{Kind: itemAsk, AskID: id})
	case domain.AskAnswered, domain.AskSuperseded:
		b.closedAsks[id] = true
	}
}

// openAsks takes the cards of the asks still open out of the turns, in the order they were asked. They end the page,
// right above the status line, so no fold holds the place a person answers in. Once answered a card stays where it was
// asked and folds with the steps around it.
func (b *threadBuilder) openAsks() []threadItem {
	var out []threadItem
	for _, tn := range b.turns {
		tn.entries = slices.DeleteFunc(tn.entries, func(e entry) bool {
			if e.item.Kind != itemAsk || b.closedAsks[e.item.AskID] {
				return false
			}
			out = append(out, e.item)
			return true
		})
	}
	return out
}

func (b *threadBuilder) thread() thread {
	b.unpostedNotes()
	th := thread{Plan: b.plan, Agent: b.agent}
	th.Open = b.openAsks()
	for _, tn := range b.turns {
		if len(tn.entries) > 0 {
			th.Items = append(th.Items, tn.items()...)
		}
	}
	for th.Lead < len(th.Items) && (th.Items[th.Lead].Kind == itemPerson || th.Items[th.Lead].Kind == itemSource) {
		th.Lead++
	}
	return th
}

// items lays a turn out. Its leading person lines stay open. A turn that ended folds all but its last agent message; one
// still working folds what came before its latest agent message. Nothing to fold, no fold.
func (tn *turn) items() []threadItem {
	lead := 0
	for lead < len(tn.entries) && (tn.entries[lead].item.Kind == itemPerson || tn.entries[lead].item.Kind == itemSource) {
		lead++
	}
	out := plain(tn.entries[:lead])
	rest := tn.entries[lead:]
	last := -1
	for i, e := range rest {
		if e.item.Kind == itemAgent {
			last = i
		}
	}
	var fold, open []entry
	switch {
	case tn.ended() && last >= 0:
		fold, open = append(append(fold, rest[:last]...), rest[last+1:]...), rest[last:last+1]
	case tn.ended():
		fold = rest
	case last > 0:
		fold, open = rest[:last], rest[last:]
	default:
		open = rest
	}
	fold, kept := noted(fold)
	if len(fold) > 0 {
		out = append(out, tn.fold(fold, rest, last))
	}
	return append(append(out, plain(kept)...), plain(open)...)
}

func plain(es []entry) []threadItem {
	out := make([]threadItem, len(es))
	for i, e := range es {
		out[i] = e.item
	}
	return out
}

// fold is the one line a turn's work folds to: "Worked for 3m 12s · 4 steps" once it ended, else "2 earlier steps · 1m 4s"
// up to its latest message.
func (tn *turn) fold(fold, rest []entry, last int) threadItem {
	steps := 0
	for _, e := range fold {
		if e.item.Kind == itemTool {
			steps++
		}
	}
	it := threadItem{Kind: itemFold, Nested: plain(fold)}
	if tn.ended() {
		it.Line = "Worked for " + lasted(tn.start, tn.end)
		if steps > 0 {
			it.Line += " · " + plural(steps, "step")
		}
		return it
	}
	dur := lasted(tn.start, rest[last].at)
	if steps == 0 {
		it.Line = "Earlier messages · " + dur
		return it
	}
	it.Line = strings.Replace(plural(steps, "step"), " ", " earlier ", 1) + " · " + dur
	return it
}
