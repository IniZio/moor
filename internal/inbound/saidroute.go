package inbound

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// notKnown is the refusal of a writer whose email no moor person has. A person is matched by email alone, never by name.
const notKnown = domain.RefusedNoPerson

// routeSaid routes a said line by its thread. The first line of a thread opens the thread's row before it starts or asks,
// so a second line at the same instant waits for that row and becomes a line of its task, or is refused, never a second
// start. A start is read before the thread is opened, so a thread it opens it keeps until its task starts.
func (s *Service) routeSaid(ctx context.Context, tx Tx, in domain.Inbound, pre read) (routed, error) {
	said := saidOf(in, pre)
	k, _ := threadKeyOf(in)
	th, found, err := tx.Thread(ctx, k)
	if err != nil {
		return routed{}, fmt.Errorf("read the thread: %w", err)
	}
	line := said.Line(in.DeliveryID)
	route := s.homed(domain.RouteSaid(threadOf(th, found), said))
	if route.Kind.Starts() {
		if pre.start, err = pre.ready(route, said.By); err != nil {
			return routed{}, err
		}
	}
	opens := route.Kind.Starts() || route.Kind == domain.RouteAsk
	if opens && !found {
		th = domain.Thread{StartedBy: said.By, Line: &line}
		if opened, err := tx.OpenThread(ctx, k, th, s.d.Clock.Now()); err != nil || !opened {
			return s.reread(ctx, tx, in, pre, err)
		}
	}
	return s.take(ctx, tx, route, said, opening{key: k, by: th.StartedBy, delivery: in.DeliveryID, start: pre.start, steer: pre.steer}, waitingLine(th, line))
}

// reread routes a line again once another transaction opened its thread first, which OpenThread waited for.
func (s *Service) reread(ctx context.Context, tx Tx, in domain.Inbound, pre read, err error) (routed, error) {
	if err != nil {
		return routed{}, fmt.Errorf("open the thread: %w", err)
	}
	return s.routeSaid(ctx, tx, in, pre)
}

// opening is the thread a start fills: its key, the starter on whose key the task runs, the delivery that starts it, the
// start read before the transaction, and for a line of a started thread whether the answer road refused it.
type opening struct {
	key      domain.ThreadKey
	by       domain.Person
	delivery string
	start    *saidStart
	steer    bool
}

func (s *Service) take(ctx context.Context, tx Tx, route domain.Route, said domain.Said, o opening, line domain.MessageData) (routed, error) {
	switch route.Kind {
	case domain.RouteRefuse:
		return routed{outcome: refusedSaid(said, route.Why), cards: refusedNote(o.key, said, route.Why)}, nil
	case domain.RouteHear:
		return s.hearThread(ctx, tx, route.Task, line, noteCard(o.key, said.Who, ""), o.steer)
	case domain.RouteAsk:
		return routed{outcome: asked(route.Choices), cards: []domain.Card{askCard(o.key, said.Name, route.Choices)}}, nil
	case domain.RouteStart, domain.RouteThread:
		out, err := s.startThread(ctx, tx, o, route.Repo, line)
		return toldNotStarted(out, o.key, said.Who), err
	}
	return routed{}, fmt.Errorf("route kind %d: %w", route.Kind, errRouteKind)
}

var errRouteKind = errors.New("no such route")

// saidOf is the said line of in, refused when its writer is no person of moor.
func saidOf(in domain.Inbound, pre read) domain.Said {
	said := *in.Said
	if said.Refused == "" && !pre.known {
		said.Refused = notKnown
	}
	return said
}

// threadKeyOf is the thread of a said line or a pick, false for a delivery that is neither.
func threadKeyOf(in domain.Inbound) (domain.ThreadKey, bool) {
	switch {
	case in.Said != nil:
		return domain.ThreadKey{Surface: string(in.Source), Ref: in.Said.Thread}, true
	case in.Pick != nil:
		return domain.ThreadKey{Surface: string(in.Source), Ref: in.Pick.Thread}, true
	}
	return domain.ThreadKey{}, false
}

// routeOn is the route of a said line or a pick on its thread's row th, nil when moor holds none, and the person a start
// runs for. A pick of a repository the organisation does not allow is refused.
func routeOn(in domain.Inbound, pre read, th *domain.Thread) (domain.Route, domain.Person) {
	if in.Said != nil {
		said := saidOf(in, pre)
		return domain.RouteSaid(th, said), said.By
	}
	route := domain.RoutePick(th, *in.Pick)
	if route.Kind == domain.RouteStart && !slices.Contains(pre.allowed, route.Repo) {
		route = domain.Route{Kind: domain.RouteRefuse, Why: domain.NotInstalled(route.Repo.Path)}
	}
	return route, in.Pick.By
}

// ready is the start pre read for the start route makes for by, or unreadStart when it read none or another, since the
// thread changed after the read: the route then claims nothing in this transaction.
func (pre read) ready(route domain.Route, by domain.Person) (*saidStart, error) {
	want := startOf(route, by)
	if st := pre.start; st != nil && st.repo == want.repo && st.by == by && st.thread == want.thread && slices.Equal(st.among, want.among) {
		return st, nil
	}
	return nil, &want
}

func threadOf(th domain.Thread, found bool) *domain.Thread {
	if !found {
		return nil
	}
	return &th
}

// waitingLine is the line a waiting thread starts with: a new try's, keeping the text the thread waited with when the
// new try only named the repository.
func waitingLine(th domain.Thread, line domain.MessageData) domain.MessageData {
	if strings.TrimSpace(line.Text) == "" && th.Line != nil {
		line.Text = th.Line.Text
	}
	return line
}

// refusedNote is the note to a writer moor takes no request from, or who is not the starter of a thread still waiting for
// its pick, in a note only they read. The first carries why moor takes none, and the surface words it with the one step
// that exists for it.
func refusedNote(k domain.ThreadKey, said domain.Said, why string) []domain.Card {
	if said.Refused != "" {
		return []domain.Card{{Kind: domain.CardNote, Thread: k, Who: said.Who, Refusal: said.Refused}}
	}
	return []domain.Card{noteCard(k, said.Who, why)}
}

func refusedSaid(said domain.Said, why string) string {
	if said.Refused != "" {
		return "refused (" + said.Refused + "): " + domain.SaidNotMember
	}
	return "refused: " + why
}

func asked(choices []domain.Repo) string {
	if len(choices) == 0 {
		return "asked which repository, among every allowed one"
	}
	names := make([]string, len(choices))
	for i, r := range choices {
		names[i] = r.String()
	}
	return "asked which repository: " + strings.Join(names, ", ")
}

// startThread starts the thread's task as its starter's prompt start, the one the web form makes, with the said line as
// the task's first line. A start moor refuses, such as one with no agent key, leaves the thread waiting, so a new try
// starts it. Of two starts at once the second finds the thread taken and routes again. The start was read before the
// transaction, which holds a connection while the start's reads take one of their own.
func (s *Service) startThread(ctx context.Context, tx Tx, o opening, repo domain.Repo, line domain.MessageData) (routed, error) {
	st := o.start
	out, err := task.New(tx, s.d.Clock, st.tasks).StartByPerson(ctx, task.StartInput{ID: st.id, Repo: repo, Prompt: line.Line(), By: o.by, RepoDefault: true, OwnsNoRepo: st.thread, Among: st.among, Known: st.names, Said: &line, InThread: true})
	if why := notStarted(err); why != "" {
		if err := tx.ClearThreadText(ctx, o.key); err != nil {
			return routed{}, fmt.Errorf("clear the thread's text: %w", err)
		}
		return routed{outcome: "not started: " + why, refused: refused{why: why, key: lackedKey(err)}}, nil
	}
	if err != nil {
		return routed{}, fmt.Errorf("start on %s: %w", repo, err)
	}
	took, err := tx.StartThread(ctx, o.key, out.Task.ID)
	if err != nil {
		return routed{}, fmt.Errorf("start the thread: %w", err)
	}
	if !took {
		return routed{}, errRaced
	}
	if err := tx.LinkInbound(ctx, domain.EventSource(o.key.Surface), o.delivery, out.Task.ID); err != nil {
		return routed{}, fmt.Errorf("link the delivery: %w", err)
	}
	effects := append(out.Effects, task.Effect{Kind: task.Started, Task: out.Task.ID})
	started := domain.Card{Kind: domain.CardStatus, Thread: o.key, Task: out.Task.ID, Starter: domain.Thread{StartedBy: o.by, Line: &line}.Starter()}
	return routed{
		outcome: "started task " + string(out.Task.ID) + " on " + repo.String(), effects: effects,
		started: &heardLine{task: out.Task.ID, line: line}, cards: []domain.Card{started},
	}, nil
}

// notStarted is why moor refused a start, as a person reads it, empty for an error that is no refusal.
func notStarted(err error) string {
	var key *domain.MissingKeyError
	var unread *task.RepoSettingsError
	var cannot *domain.StartRefusedError
	switch {
	case errors.As(err, &key), errors.As(err, &unread), errors.As(err, &cannot):
		return strings.TrimPrefix(err.Error(), "Not started: ")
	case errors.Is(err, task.ErrBadInput):
		return "no prompt after the repository's name"
	}
	return ""
}

// hearSaid passes a line to its thread's task, which reopens, holds or steers, as a GitHub mention is. A task that ended
// and refuses the line shows its writer the note ended, which says what became of the task. A line that changed what the
// thread's status says of the task, such as one that woke an idle task to wait for its slot, shows the status again
// once the transaction commits: the task service runs no watcher inside a transaction.
func (s *Service) hearSaid(ctx context.Context, tx Tx, id domain.TaskID, line domain.MessageData, ended domain.Card) (routed, error) {
	t, err := tx.Load(ctx, id)
	if err != nil {
		return routed{}, fmt.Errorf("load task %s: %w", id, err)
	}
	out, err := task.New(tx, s.d.Clock, s.d.Config).Hear(ctx, id, line)
	if why := notHeard(t, err); why != "" {
		return routed{outcome: why, cards: cannotContinue(t, err, ended)}, nil
	}
	if err != nil {
		return routed{}, fmt.Errorf("pass the line to task %s: %w", id, err)
	}
	outcome := "passed to task " + string(id)
	if t.Ended() && out.Task.State == domain.Queued {
		outcome += ", which starts again"
	}
	var cards []domain.Card
	if domain.LineChanged(t, out.Task) {
		cards = []domain.Card{{Kind: domain.CardStatus, Thread: ended.Thread, Task: id}}
	}
	return routed{outcome: outcome, effects: out.Effects, heard: &heardLine{task: id, line: line}, cards: cards}, nil
}

// cannotContinue is the note for a line its task refused because it ended for good, none for any other refusal.
func cannotContinue(t domain.Task, err error, note domain.Card) []domain.Card {
	if !errors.Is(err, domain.ErrRefused) || t.State.Live() {
		return nil
	}
	note.Task, note.Text = t.ID, domain.SaidEnded(t)
	return []domain.Card{note}
}

// notHeard is the outcome of a line its task refused, in the design's words for a stopped task and a starter whose key
// is gone, empty for an error that is no refusal.
func notHeard(t domain.Task, err error) string {
	var gone *domain.KeyGoneError
	switch {
	case errors.As(err, &gone):
		return "not passed: Not sent: " + gone.Error() + "."
	case errors.Is(err, domain.ErrRefused) && (t.State == domain.Cancelled || t.State == domain.Superseded):
		return "not passed: " + domain.SaidStopped
	}
	return notPassed(t, err)
}
