package web

import (
	"encoding/json"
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
}

// walk calls f on every item, and on those inside a fold.
func (th thread) walk(f func(threadItem)) { walkItems(th.Items, f) }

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
	tn   *turn
	i, j int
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
}

// sourcedMessage is a message row with the time its source gave it, which is the row's own time when it gave none.
type sourcedMessage struct {
	domain.MessageData
	At time.Time `json:"at"`
}

func threadFor(t domain.Task, rows []domain.EventRow, by string, names personNames) thread {
	var p *promptLine
	if t.Prompt != "" {
		p = &promptLine{By: by, Text: t.Prompt, At: t.CreatedAt}
		if _, byEvent := t.StartedBy.Event(); byEvent {
			p.By = ""
		}
	}
	return threadOf(p, rows, names)
}

func threadOf(prompt *promptLine, rows []domain.EventRow, names personNames) thread {
	b := &threadBuilder{names: names, tools: map[string]slot{}, lines: map[string]slot{}}
	if prompt != nil {
		b.cur(prompt.At).entries = append(b.cur(prompt.At).entries, entry{threadItem{Kind: itemPerson, By: prompt.By, Paras: paragraphs(prompt.Text)}, prompt.At})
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

func (b *threadBuilder) add(at time.Time, it threadItem) slot {
	tn := b.cur(at)
	tn.entries = append(tn.entries, entry{it, at})
	return slot{tn: tn, i: len(tn.entries) - 1}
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
		domain.KindPolicy, domain.KindError, domain.KindOutput:
	}
}

func (b *threadBuilder) note(r domain.EventRow) {
	var d domain.NoteData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	if phase, _ := domain.NotePhase(d.Text); phase == domain.PhaseTurn {
		if n := len(b.turns); n > 0 && !b.turns[n-1].ended() {
			b.turns[n-1].end = r.At
		}
	}
}

func (b *threadBuilder) message(r domain.EventRow) {
	var d sourcedMessage
	if json.Unmarshal(r.Data, &d) != nil || len(paragraphs(d.Text)) == 0 {
		return
	}
	at := r.At
	if !d.At.IsZero() {
		at = d.At
	}
	it := threadItem{Kind: itemPerson, Paras: paragraphs(d.Text)}
	if d.Role == domain.RoleAgent {
		it.Kind = itemAgent
		b.agent = true
	} else if d.By != "" {
		it.By = b.names.label(d.By)
	}
	if s, ok := b.lines[d.ID]; ok && d.ID != "" {
		s.tn.entries[s.i].item = it
		return
	}
	s := b.add(at, it)
	if d.ID != "" {
		b.lines[d.ID] = s
	}
}

func (b *threadBuilder) tool(r domain.EventRow) {
	var d domain.ToolData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	b.agent = true
	if s, ok := b.tools[d.ID]; ok {
		s.tn.entries[s.i].item.Tools[s.j] = toolOf(d)
		return
	}
	tn := b.cur(r.At)
	if n := len(tn.entries); n == 0 || tn.entries[n-1].item.Kind != itemTools {
		tn.entries = append(tn.entries, entry{threadItem{Kind: itemTools}, r.At})
	}
	i := len(tn.entries) - 1
	b.tools[d.ID] = slot{tn, i, len(tn.entries[i].item.Tools)}
	tn.entries[i].item.Tools = append(tn.entries[i].item.Tools, toolOf(d))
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
	if json.Unmarshal(r.Data, &d) == nil && d.Event == domain.AskCreated {
		b.add(r.At, threadItem{Kind: itemAsk, AskID: strconv.FormatInt(d.Ask, 10)})
	}
}

func (b *threadBuilder) thread() thread {
	th := thread{Plan: b.plan, Agent: b.agent}
	for _, tn := range b.turns {
		for i := range tn.entries {
			if it := &tn.entries[i].item; it.Kind == itemTools {
				it.Line, it.Status = foldLine(it.Tools), toolsStatus(it.Tools)
			}
		}
		th.Items = append(th.Items, tn.items()...)
	}
	return th
}

// items lays a turn out. Its leading person lines stay open. A turn that ended folds all but its last agent message; one
// still working folds what came before its latest agent message. Nothing to fold, no fold.
func (tn *turn) items() []threadItem {
	lead := 0
	for lead < len(tn.entries) && tn.entries[lead].item.Kind == itemPerson {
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
	if len(fold) > 0 {
		out = append(out, tn.fold(fold, rest, last))
	}
	return append(out, plain(open)...)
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
		steps += len(e.item.Tools)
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
