package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// inboxKeeps is how long Done keeps what a person dealt with.
const inboxKeeps = 30 * 24 * time.Hour

// inboxAct is what a card offers: answer a question, apply or drop a change, or open the task.
type inboxAct string

const (
	actAnswer  inboxAct = "answer"
	actDecide  inboxAct = "decide"
	actOpen    inboxAct = "open"
	actBlocked inboxAct = "blocked"
)

type inboxCard struct {
	// Key names the item in the page's address, /inbox?item=Key, and in the ids of its row.
	Key        string
	Kind       domain.InboxKind
	Tag, Class string
	// Title is the task's title, Glyph its state as the task list draws it, What the line that says what happened, and
	// At the time it happened.
	Title, Glyph, What, At string
	// Agent is the launcher that runs the task, which the lines name as the one that asks or proposes.
	Agent string
	// Source is the task or saved task the item is about, a link unless it is the person's own task.
	Source, SourceHref string
	Repo, Age          string
	TaskID, AskID      string
	Head, HeadHref     string
	Body, Why          string
	Act                inboxAct
	Options            []string
	Diff               []domain.DiffLine
	Version            string
	// Apply is the label of a proposal's Apply, which names the version it makes.
	Apply   string
	Access  []string
	Refusal string // why Apply is refused, empty when it is not; Apply is then off
	// Open is the button that goes to the task: Open result for a task that finished, else Open task.
	Open string
	Href string
	// Chips are what an ended task produced, drawn as on the Tasks rows.
	Chips []chipView
	// RaisedLine counts the look and blocked rows of the ended task's newest report in the task's own words, as made at
	// publish. Raised are those rows, read only for the item the detail draws.
	Raised     []raisedRow
	RaisedLine string
	Watch      domain.Watch
	BlockedID  string
	// Choices of a blocked card settle every listed host; Hosts are its first rows and MoreHosts the folded rest.
	Choices   []blockedChoice
	Hosts     []blockedRow
	MoreHosts []blockedRow
}

type inboxRow struct {
	Tag, Class, Head, Sub, Repo, Age, Href string
}

type inboxView struct {
	Page          page
	List          string
	Waiting, Done int
	Watching      int
	Cards         []inboxCard
	Rows          []inboxRow
	// Sel is the waiting item the detail shows, nil when nothing waits; Opened says the address names it, so a phone
	// shows the detail in place of the list.
	Sel    *inboxDetail
	Opened bool
	Stamp  string
	// MarkAll is the hx-vals of Mark all done: the ended tasks this page lists, empty when there are none.
	MarkAll string
}

var inboxTags = map[domain.InboxKind]struct{ Word, Class string }{
	domain.InboxQuestion: {"Question", "info"}, domain.InboxProposal: {"Proposal", "acc"},
	domain.InboxDone: {"Done", "ok"}, domain.InboxFailed: {"Failed", "bad"}, domain.InboxBlocked: {"Blocked request", "warn"},
	domain.InboxDecided: {"Blocked request", "warn"},
}

// inbox reads what waits on the person and what they dealt with, without a Notify as nothing.
func (s *server) inbox(ctx context.Context) (domain.Inbox, personNames, error) {
	if s.deps.Notify == nil {
		return domain.Inbox{}, personNames{}, nil
	}
	me, sight := personOf(ctx), sightOf(ctx)
	since := s.now().Add(-inboxKeeps)
	read, err := s.deps.Notify.InboxOf(ctx, me, since)
	if err != nil {
		return domain.Inbox{}, nil, fmt.Errorf("inbox of %s: %w", me, err)
	}
	unseen := func(t domain.Task) bool { return !sight.Sees(t.Repo) }
	tasks, decidedTasks := slices.DeleteFunc(read.Tasks, unseen), slices.DeleteFunc(read.DecidedTasks, unseen)
	ids := make([]domain.TaskID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	seen, err := s.deps.Notify.Seen(ctx, me, ids)
	if err != nil {
		return domain.Inbox{}, nil, fmt.Errorf("inbox of %s: %w", me, err)
	}
	aud, names, err := s.audience(ctx, slices.Concat(tasks, decidedTasks))
	if err != nil {
		return domain.Inbox{}, nil, fmt.Errorf("inbox of %s: %w", me, err)
	}
	return domain.InboxOf(domain.InboxInput{Me: me, Tasks: tasks, Asks: read.Asks, Blocked: read.Blocked, Decided: read.Decided, DecidedTasks: decidedTasks, Seen: seen, Aud: aud, Now: s.now(), Since: since}), names, nil
}

// waitingTasks lists each task that something waits on the person for, once.
func waitingTasks(box domain.Inbox) []domain.TaskID {
	var ids []domain.TaskID
	for _, it := range box.Waiting {
		for _, t := range it.On() {
			if !slices.Contains(ids, t.ID) {
				ids = append(ids, t.ID)
			}
		}
	}
	return ids
}

// waitingIn keeps the listed tasks that something waits on the person for, newest item first, with a line on each.
func waitingIn(box domain.Inbox, listed []domain.TaskListing) ([]domain.TaskListing, map[domain.TaskID]string) {
	var items []domain.TaskListing
	why := map[domain.TaskID]string{}
	for _, it := range box.Waiting {
		for _, t := range it.On() {
			i := slices.IndexFunc(listed, func(l domain.TaskListing) bool { return l.Task.ID == t.ID })
			if _, seen := why[t.ID]; i >= 0 && !seen {
				why[t.ID] = inboxSummary(it)
				items = append(items, listed[i])
			}
		}
	}
	return items, why
}

// inboxSummary says in a line what an item is and why it reached the person, for the task list's for-you filter.
func inboxSummary(it domain.InboxItem) string {
	a := it.Ask
	switch {
	case it.Kind == domain.InboxBlocked:
		return "blocked requests: " + it.Blocked[0].Host + " · " + it.Why
	case a == nil:
		return "ended: " + it.Why
	case a.Spec != nil && a.Spec.File != "":
		return "saved task change: " + domain.FirstLine(a.Text) + " · " + it.Why
	case a.Spec != nil:
		return "repository settings change: " + domain.FirstLine(a.Text) + " · " + it.Why
	case a.Kind == domain.AskPropose:
		return "home change: " + a.Branch + " · " + it.Why
	}
	return "asks: " + domain.FirstQuestion(a.Text) + " · " + it.Why
}

// inboxBadge is the count on Inbox in the rail, empty at zero so no badge shows.
func inboxBadge(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// inboxCount answers the rail's request for the count on Inbox, which is zero when the Inbox cannot be read.
func (s *server) inboxCount(w http.ResponseWriter, r *http.Request) {
	n := 0
	if box, _, err := s.inbox(r.Context()); err == nil {
		n = len(box.Waiting)
	}
	render(w, r, http.StatusOK, inboxTag(&n))
}

func (s *server) inboxPage(w http.ResponseWriter, r *http.Request) {
	box, names, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	v := inboxView{Page: s.pageData(r), List: "waiting", Waiting: len(box.Waiting), Done: len(box.Done), Watching: len(s.watchesOf(r.Context()))}
	v.Page.Inbox = &v.Waiting
	if r.URL.Query().Get("list") == "done" {
		v.List = "done"
	}
	if s.deps.Tasks != nil {
		if v.Stamp, err = s.deps.Tasks.TaskStamp(r.Context(), sightOf(r.Context())); err != nil {
			serverError(w, r, err)
			return
		}
	}
	now := s.now()
	v.Cards = s.cardsOf(r.Context(), box, names)
	v.MarkAll = markAllVals(box.Notices())
	for _, it := range box.Done {
		v.Rows = append(v.Rows, s.rowOfDone(it, personOf(r.Context()), names, now))
	}
	if v.List == "waiting" {
		key := r.URL.Query().Get("item")
		at := slices.IndexFunc(v.Cards, func(c inboxCard) bool { return c.Key == key })
		v.Opened = at >= 0
		v.Sel = s.detailOf(r.Context(), v.Cards, max(at, 0), names)
	}
	render(w, r, http.StatusOK, inboxScreen(v))
}

func (s *server) cardsOf(ctx context.Context, box domain.Inbox, names personNames) []inboxCard {
	now := s.now()
	made := s.outputsOfEnded(ctx, box)
	cards := make([]inboxCard, len(box.Waiting))
	for i, it := range box.Waiting {
		cards[i] = s.cardOf(ctx, it, names, now)
		if it.Ended() {
			cards[i].Chips = chipsOf(made[it.Task.ID])
		}
		if it.Kind == domain.InboxDone {
			cards[i].RaisedLine = made[it.Task.ID].Raised
		}
		cards[i].What = cards[i].happened()
	}
	return cards
}

// outputsOfEnded lists the ended tasks of the waiting items in one read, the one the Tasks list makes for its rows, so
// no card reads its own. A failed read leaves the cards without chips and does not fail the page.
func (s *server) outputsOfEnded(ctx context.Context, box domain.Inbox) map[domain.TaskID]domain.TaskListing {
	var ids []domain.TaskID
	for _, it := range box.Waiting {
		if it.Ended() {
			ids = append(ids, it.Task.ID)
		}
	}
	if len(ids) == 0 || s.deps.Tasks == nil {
		return nil
	}
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{IDs: ids, Sight: sightOf(ctx), Limit: len(ids)})
	if err != nil {
		log.Printf("outputs of the ended tasks in the inbox: %v", err)
		return nil
	}
	made := make(map[domain.TaskID]domain.TaskListing, len(list.Items))
	for _, l := range list.Items {
		made[l.Task.ID] = l
	}
	return made
}

// cardOf draws a waiting item. A question or change the agent can no longer take is only opened, as its task ended.
func (s *server) cardOf(ctx context.Context, it domain.InboxItem, names personNames, now time.Time) inboxCard {
	t := it.Task
	row := s.rowFor(domain.TaskListing{Task: t}, names)
	tag := inboxTags[it.Kind]
	c := inboxCard{
		Key: itemKey(it), Kind: it.Kind, Title: row.Title, Glyph: "needs", At: hhmm(it.At), Agent: cmp.Or(t.Harness, "agent"),
		Tag: tag.Word, Class: tag.Class, Source: row.Title, SourceHref: row.Href, Repo: row.Repo, Age: ago(now, it.At),
		TaskID: string(t.ID), Why: it.Why, Watch: it.Watch, Act: actOpen, Href: row.Href, HeadHref: row.Href, Open: "Open task",
	}
	if it.Kind == domain.InboxBlocked {
		fillBlocked(ctx, &c, it, s.orgRules(ctx))
		return c
	}
	a := it.Ask
	if a == nil {
		c.Head, c.Source, c.SourceHref = row.Title, "", ""
		if it.Kind == domain.InboxDone {
			c.Open, c.Glyph = "Open result", "done"
		} else {
			c.Body, c.Glyph = domain.FirstLine(t.Failure), "failed"
			if t.State == domain.Unanswered {
				c.Tag = "Unanswered"
			}
		}
		return c
	}
	c.AskID = strconv.FormatInt(a.ID, 10)
	switch {
	case a.Spec != nil:
		s.fillSpec(ctx, &c, t, *a, names, now)
	case a.Kind == domain.AskQuestion:
		c.Head, c.Body = questionParts(a.Text)
		if !t.Ended() {
			c.Act, c.Options = actAnswer, a.Options
		}
	default:
		c.Head, c.Body = domain.FirstLine(a.Text), homeChangeNote(*a)
	}
	return c
}

func homeChangeNote(a domain.Ask) string {
	if a.Change != "" {
		return changeName(a.Change) + " on branch " + a.Branch + " of the team home"
	}
	return "A held-out change waits on branch " + a.Branch + " of the team home"
}

// questionParts splits an ask at its first question mark, so the question is the title and the rest is the reason.
func questionParts(text string) (head, body string) {
	text = strings.TrimSpace(text)
	if q, rest, ok := strings.Cut(text, "?"); ok && !strings.Contains(q, "\n") {
		return q + "?", strings.TrimSpace(rest)
	}
	head, body, _ = strings.Cut(text, "\n")
	return strings.TrimSpace(head), strings.TrimSpace(body)
}

// fillSpec sets the card of a proposal of a saved task's or the repository's spec: its diff, and Apply and Drop while the
// agent can still take the decision.
func (s *server) fillSpec(ctx context.Context, c *inboxCard, t domain.Task, a domain.Ask, names personNames, now time.Time) {
	c.Head = domain.FirstLine(a.Text)
	switch {
	case a.Spec.File == "":
		c.Source, c.SourceHref = "Repository settings", "/repositories"
	case strings.HasPrefix(a.Spec.File, domain.SavedSpecDir):
		c.Source, c.SourceHref = "Saved task "+strings.TrimSuffix(strings.TrimPrefix(a.Spec.File, domain.SavedSpecDir), ".yaml"), savedTaskHref(a.Spec.File)
	}
	c.HeadHref = c.SourceHref
	views := asksOf(t, []domain.Ask{a}, names, now)
	s.specDiffs(ctx, t, []domain.Ask{a}, views)
	v := views[0]
	if v.State != askSpec {
		c.Body = v.Note
		return
	}
	c.Act, c.Diff, c.Body, c.Access, c.Refusal = actDecide, diffExcerpt(v.Diff), v.Reach, v.accessApart(), v.Refusal
	c.Version = fmt.Sprintf("Version %d → %d", v.Base, v.Base+1)
	c.Apply = fmt.Sprintf("Apply to v%d", v.Base+1)
}

// diffRow is one line of a proposal's diff as the card draws it.
type diffRow domain.DiffLine

func lineOf(l domain.DiffLine) diffRow { return diffRow(l) }

func (d diffRow) sign() string {
	switch d.Kind {
	case domain.DiffAdded:
		return "+"
	case domain.DiffRemoved:
		return "-"
	case domain.DiffSame:
	}
	return ""
}

func (d diffRow) class() string { return diffTone(d.Kind) }

// firstChange is the first line of the diff that was added or removed, the one the card shows before Show all.
func firstChange(lines []domain.DiffLine) diffRow {
	i := slices.IndexFunc(lines, func(l domain.DiffLine) bool { return l.Kind != domain.DiffSame })
	if i < 0 {
		return diffRow{}
	}
	return diffRow(lines[i])
}

// diffExcerpt keeps the changed lines of a diff with two lines around each, and a … for the lines left out, so a card
// shows what a proposal changes and not the whole document.
func diffExcerpt(lines []domain.DiffLine) []domain.DiffLine {
	const around = 2
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Kind == domain.DiffSame {
			continue
		}
		for j := max(i-around, 0); j <= min(i+around, len(lines)-1); j++ {
			keep[j] = true
		}
	}
	if !slices.Contains(keep, true) {
		return lines
	}
	var out []domain.DiffLine
	for i, l := range lines {
		switch {
		case keep[i]:
			out = append(out, l)
		case i == 0 || keep[i-1]:
			out = append(out, domain.DiffLine{Text: "…"})
		}
	}
	return out
}

func (s *server) rowOfDone(it domain.InboxItem, me domain.Person, names personNames, now time.Time) inboxRow {
	t := it.Task
	row := s.rowFor(domain.TaskListing{Task: t}, names)
	tag := inboxTags[it.Kind]
	out := inboxRow{Tag: tag.Word, Class: tag.Class, Sub: row.Title, Repo: row.Repo, Age: ago(now, it.DoneAt), Href: row.Href}
	a := it.Ask
	switch {
	case it.Kind == domain.InboxDecided:
		out.Head, out.Sub = decidedHead(it, row.Title), "by "+byWho(it.Blocked[0].DecidedBy, me, names)
	case a == nil:
		out.Head, out.Sub = "Done with this task", row.Title
	case a.Spec != nil:
		out.Head = "You dropped: " + domain.FirstLine(a.Text)
		if a.Answer == domain.ApplyAnswer {
			out.Head = "You applied: " + domain.FirstLine(a.Text)
		}
	default:
		out.Head = fmt.Sprintf("You answered %q", a.Answer)
	}
	return out
}

// inboxAnswer answers a question, or applies or drops a change, through the answer the run page and the person tools use.
func (s *server) inboxAnswer(w http.ResponseWriter, r *http.Request) {
	ask, err := strconv.ParseInt(chi.URLParam(r, "ask"), 10, 64)
	answer := strings.TrimSpace(cmp.Or(r.PostFormValue("pick"), r.PostFormValue("text")))
	if err != nil || answer == "" || len(answer) > 64<<10 {
		inboxRefused(w, r, http.StatusUnprocessableEntity, "Pick an answer or write one.")
		return
	}
	got, err := s.answer(r.Context(), taskID(r), ask, answer, personOf(r.Context()), sightOf(r.Context()))
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale):
		inboxRefused(w, r, http.StatusConflict, "The saved task changed since this was proposed, so nothing was applied. Open the task to see it.")
	case errors.Is(err, domain.ErrNotFound):
		inboxRefused(w, r, http.StatusNotFound, "That question is not there any more.")
	case errors.Is(err, domain.ErrRefused):
		inboxRefused(w, r, http.StatusConflict, err.Error())
	case err != nil:
		serverError(w, r, err)
	default:
		s.inboxSettled(w, r, func(it domain.InboxItem) bool { return it.Ask != nil && it.Ask.ID == ask },
			inboxSettle{Key: "ask-" + chi.URLParam(r, "ask"), Line: settleText(got), Msg: doneText(got) + " Moved to Done."})
	}
}

// settleText is the line an answered item leaves in the list.
func settleText(a domain.Ask) string {
	switch {
	case a.Spec == nil:
		return "Answered: " + a.Answer
	case a.Answer == domain.ApplyAnswer:
		return "Applied: " + domain.FirstLine(a.Text)
	}
	return "Dropped: " + domain.FirstLine(a.Text)
}

func doneText(a domain.Ask) string {
	switch {
	case a.Spec == nil && a.Delivery == domain.AnswerUndelivered:
		return fmt.Sprintf("Answered %q, but it did not reach the agent: %s.", a.Answer, a.Undelivered)
	case a.Spec == nil:
		return fmt.Sprintf("Answered %q.", a.Answer)
	case a.Answer == domain.ApplyAnswer:
		return "Applied."
	}
	return "Dropped."
}

// inboxDone marks the person's ended task done, which opening its page does as well. Unlike a decision it can be taken
// back, so it answers with the Undo that Mark all done offers.
func (s *server) inboxDone(w http.ResponseWriter, r *http.Request) {
	if s.deps.Notify == nil {
		s.notFound(w, r)
		return
	}
	was, err := s.deps.Notify.MarkAllSeen(r.Context(), personOf(r.Context()), []domain.TaskID{taskID(r)})
	if err != nil {
		serverError(w, r, err)
		return
	}
	s.inboxSettled(w, r, func(it domain.InboxItem) bool {
		return it.Ask == nil && it.Kind != domain.InboxBlocked && it.Task.ID == taskID(r)
	}, inboxSettle{Key: "task-" + string(taskID(r)), Line: "Marked done", Msg: "Marked done. Moved to Done.", Undo: markedVals(was)})
}

func inboxRefused(w http.ResponseWriter, r *http.Request, status int, msg string) {
	w.Header().Set("HX-Reswap", "none")
	render(w, r, status, toastResponse(msg))
}

func (s *server) inboxRoutes(r chi.Router) {
	r.Get("/inbox", s.inboxPage)
	r.Get("/inbox/count", s.inboxCount)
	r.With(s.onTask(changeTask)).Post("/inbox/tasks/{id}/asks/{ask}/answer", s.inboxAnswer)
	r.With(s.onTask(seeTask)).Post("/inbox/tasks/{id}/done", s.inboxDone)
	r.Post("/inbox/done", s.inboxDoneAll)
	r.Post("/inbox/done/undo", s.inboxUndoDone)
	r.With(s.onTask(changeTask)).Post("/inbox/tasks/{id}/blocked/{bid}", s.inboxBlocked)
}

func inboxURL(card inboxCard, path string) string {
	return "/inbox/tasks/" + url.PathEscape(card.TaskID) + path
}
