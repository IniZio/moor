package web

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// inboxDetail is the waiting item the Inbox shows beside its list: the card, the task's facts and what the task did
// up to it. Next is the item after it in the list, which an answer moves to.
type inboxDetail struct {
	inboxCard
	Next   string
	Fields []inboxField
	Ledger []inboxLedgerRow
}

type inboxField struct {
	Name, Value string
	Mono        bool
}

// inboxLedgerRow is one thing the task did: when, in words, and the part's log when it has one.
type inboxLedgerRow struct {
	At, Text, Log string
}

// itemKey names an item in the page's address: a question or proposal by its ask, a scope's blocked requests by the
// task that holds them, a failed Prepare by its task, an ended task by itself.
func itemKey(it domain.InboxItem) string {
	switch {
	case it.Box != nil:
		return "blocked-" + string(it.Box.Key)
	case it.Kind == domain.InboxBlocked:
		return "blocked-" + string(it.Task.ID)
	case it.Kind == domain.InboxPrepare:
		return "prepare-" + string(it.Task.ID)
	case it.Ask != nil:
		return "ask-" + strconv.FormatInt(it.Ask.ID, 10)
	}
	return "task-" + string(it.Task.ID)
}

// happened says in a line what reached the person: the agent's question or proposal, the first refused request, or
// how the task ended.
func (c inboxCard) happened() string {
	switch {
	case c.RaisedLine != "":
		return c.RaisedLine
	case c.Kind == domain.InboxBlocked && len(c.Hosts) > 0:
		method, path, _ := strings.Cut(c.Hosts[0].Request, " ")
		return "Blocked: " + method + " " + c.Hosts[0].Name + path
	case c.Kind == domain.InboxQuestion:
		return c.Agent + " asks: " + c.Head
	case c.Kind == domain.InboxProposal && c.Subject != "":
		return c.Agent + " proposes a change to " + c.Subject
	case c.Kind == domain.InboxProposal:
		return c.Agent + " proposes: " + c.Head
	case c.Kind == domain.InboxPrompt:
		return c.Agent + " is waiting at a terminal prompt"
	case c.Kind == domain.InboxPrepare:
		return c.Body
	}
	what := make([]string, len(c.Chips))
	for i, ch := range c.Chips {
		what[i] = ch.Text
	}
	return c.Tag + ": " + cmp.Or(c.Body, strings.Join(what, ", "), "nothing published")
}

// kicker is the small line over the open event: who asks or proposes, and nothing over blocked requests, which head
// themselves, or over a task that ended.
func (c inboxCard) kicker() string {
	switch c.Kind {
	case domain.InboxQuestion:
		return c.Agent + " asks you"
	case domain.InboxProposal:
		return c.Agent + " proposes"
	case domain.InboxBlocked, domain.InboxDone, domain.InboxFailed, domain.InboxDecided, domain.InboxPrompt, domain.InboxPrepare:
	}
	return ""
}

// eventTitle is the open event's heading: the question, the proposal, "Blocked requests", or how the task ended.
func (c inboxCard) eventTitle() string {
	if c.Kind == domain.InboxDone || c.Kind == domain.InboxFailed {
		return c.Tag
	}
	return c.Head
}

// ended tells an ended task's item, which Mark done takes out of Waiting.
func (c inboxCard) ended() bool {
	return c.Act == actOpen && c.AskID == "" && c.Kind != domain.InboxBlocked && c.Kind != domain.InboxPrompt
}

// nextKey is the item after the one at i, or the one before it when it is the last, so an answer always moves on.
// shortAge is an age as a narrow column shows it, 12m for 12m ago.
func shortAge(age string) string {
	if age == "just now" {
		return "now"
	}
	return strings.TrimSuffix(age, " ago")
}

// shortRepo is a repository's name without its owner, as the rows and the detail's head show it.
func shortRepo(repo string) string {
	return repo[strings.LastIndex(repo, "/")+1:]
}

func nextKey(cards []inboxCard, i int) string {
	switch {
	case i+1 < len(cards):
		return cards[i+1].Key
	case i > 0:
		return cards[i-1].Key
	}
	return ""
}

// detailOf draws the card at i with its task's facts and ledger, nil when there is no card. A task that cannot be read
// leaves the ledger out and does not fail the page.
func (s *server) detailOf(ctx context.Context, cards []inboxCard, i int, names personNames) *inboxDetail {
	if i >= len(cards) {
		return nil
	}
	d := &inboxDetail{inboxCard: cards[i], Next: nextKey(cards, i)}
	if d.Subject != "" {
		if d.SubjectField != "" {
			d.Fields = append(d.Fields, inboxField{Name: d.SubjectField, Value: d.Subject})
		}
		d.Fields = append(d.Fields, inboxField{Name: "Proposed by", Value: d.Agent})
		return d
	}
	if s.deps.Tasks == nil || d.TaskID == "" {
		return d
	}
	if d.RaisedLine != "" {
		d.Raised = s.raisedOf(ctx, domain.TaskID(d.TaskID))
	}
	t, rows, err := s.loadRun(ctx, domain.TaskID(d.TaskID))
	if err != nil {
		log.Printf("ledger of task %s in the inbox: %v", d.TaskID, err)
		return d
	}
	d.Fields = fieldsOf(t)
	if d.Glyph == "needs" {
		d.Fields[0].Value = "Needs you"
	}
	d.Ledger = ledgerOf(t, rows, names, s.now())
	return d
}

// fieldsOf is the task's facts line: its state, where and with what it runs, and when it started.
func fieldsOf(t domain.Task) []inboxField {
	out := []inboxField{{Name: "State", Value: stateLabel(t)}}
	if t.Runner != "" {
		out = append(out, inboxField{Name: "Host", Value: string(t.Runner), Mono: true})
	}
	if t.Harness != "" {
		out = append(out, inboxField{Name: "Agent", Value: t.Harness})
	}
	return append(out, inboxField{Name: "Started", Value: hhmm(t.CreatedAt), Mono: true})
}

// ledgerOf is what the task did, a row for its start and one for each part it reached, with that part's log.
func ledgerOf(t domain.Task, rows []domain.EventRow, names personNames, now time.Time) []inboxLedgerRow {
	tl := readTimeline(t, rows)
	tl.names = names
	out := []inboxLedgerRow{{At: hhmm(t.CreatedAt), Text: "Started by " + startedBy(t, names) + ", " + startedDetail(t) + "."}}
	for _, p := range partsOf(t, tl, now) {
		at := tl.since
		if spans := tl.spans[p.Key]; len(spans) > 0 {
			at = spans[0].from
		}
		out = append(out, inboxLedgerRow{At: hhmm(at), Text: p.Name + " " + p.Head + ".", Log: "/tasks/" + string(t.ID) + "/" + p.Key})
	}
	return out
}

// inboxSettled answers an action on the item acted, which leaves its settle line unless an item still holds it: the
// row gives way to the line, the item after it is selected and drawn in the detail, and the counts follow.
func (s *server) inboxSettled(w http.ResponseWriter, r *http.Request, holds func(domain.InboxItem) bool, acted inboxSettle) {
	box, names, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	cards := s.cardsOf(r.Context(), box, names)
	at := slices.IndexFunc(box.Waiting, holds)
	settled := at < 0
	if settled {
		next := r.PostFormValue("next")
		at = max(slices.IndexFunc(cards, func(c inboxCard) bool { return c.Key == next }), 0)
	}
	sel := s.detailOf(r.Context(), cards, at, names)
	where := "/inbox"
	if sel != nil {
		where += "?item=" + sel.Key
	}
	w.Header().Set("HX-Replace-Url", where)
	if !settled {
		acted.Line = ""
	}
	acted.Sel, acted.MarkAll, acted.Waiting, acted.Done = sel, markAllVals(box.Notices()), len(box.Waiting), len(box.Done)
	render(w, r, http.StatusOK, inboxSettledResponse(acted))
}

// rowTarget is the row the selected row's redraw replaces: its own, or, while the item acted on still waits under a
// new key, that item's.
func (s inboxSettle) rowTarget() string {
	if s.Line == "" {
		return s.Key
	}
	return s.Sel.Key
}

// tone is the mark of the toast: the warning mark when Warn holds, else the success mark.
func (s inboxSettle) tone() toastTone {
	if s.Warn {
		return toastWarn
	}
	return toastOK
}

// inboxSettle is what an answer to an action on one item redraws.
type inboxSettle struct {
	Msg  string
	Undo undoAction
	// Warn draws the toast with the warning mark, for an answer that settled the item without doing what was asked.
	Warn bool
	// Key is the item acted on and Line its settle line, empty while it still waits.
	Key, Line     string
	Sel           *inboxDetail
	MarkAll       string
	Waiting, Done int
}
