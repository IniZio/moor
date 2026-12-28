package inbound

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const (
	// keptBatch is how many kept deliveries one pass reads.
	keptBatch = 50
	// keptTries is how many passes may fail a kept delivery before its outcome says why it was given up.
	keptTries = 5
	// raceTries is how many times a pass routes a delivery again at once after another replica's start won its thread.
	raceTries = 3
)

// errRaced is a route that found its thread started by another transaction meanwhile: routed again, it reads that task.
var errRaced = errors.New("another start took the thread first")

// Keep stores a chat surface's delivery as it came, once by its key, and reads nothing else, so the caller can
// acknowledge it within the surface's bound. A pass reads, routes and finishes it after. A delivery the caller already
// set aside comes with its outcome and no body, and no pass reads it.
func (s *Service) Keep(ctx context.Context, ev domain.InboundEvent) error {
	ev.ReceivedAt = s.d.Clock.Now()
	if ev.Outcome == "" {
		ev.Outcome = domain.UnreadDelivery
	}
	if _, err := s.d.Said.RecordInbound(ctx, ev); err != nil {
		return fmt.Errorf("keep delivery %s: %w", ev.DeliveryID, err)
	}
	return nil
}

// ReadKept reads, routes and finishes the deliveries of source kept and not read yet, oldest first. A delivery that fails
// stays kept for the next pass, until keptTries passes failed it and its outcome says why.
func (s *Service) ReadKept(ctx context.Context, source domain.EventSource, r SaidReader) {
	kept, err := s.d.Said.UnreadInbound(ctx, source, keptBatch)
	if err != nil {
		s.d.Log.Warn("read kept deliveries", "source", source, "err", err)
		return
	}
	for _, ev := range kept {
		if ctx.Err() != nil {
			return
		}
		s.readOne(ctx, ev, r)
	}
}

func (s *Service) readOne(ctx context.Context, ev domain.InboundEvent, r SaidReader) {
	err := errRaced
	for i := 0; i < raceTries && errors.Is(err, errRaced); i++ {
		err = s.routeKept(ctx, ev, r)
	}
	if err == nil || ctx.Err() != nil || errors.Is(err, errClaimWait) {
		return
	}
	tries, terr := s.d.Said.TriedInbound(ctx, ev.Source, ev.DeliveryID)
	if terr != nil || tries < keptTries {
		s.d.Log.Warn("a kept delivery was not read", "delivery", ev.DeliveryID, "tries", tries, "err", errors.Join(err, terr))
		return
	}
	why := "not read after " + strconv.Itoa(tries) + " tries: " + domain.SourceReason(err)
	if ferr := s.d.Said.FinishInbound(ctx, ev.Source, ev.DeliveryID, why); ferr != nil {
		s.d.Log.Warn("give up a kept delivery", "delivery", ev.DeliveryID, "err", ferr)
	}
}

// routeKept reads a kept delivery, then claims, routes and finishes it in one transaction, so of two replicas one does.
func (s *Service) routeKept(ctx context.Context, ev domain.InboundEvent, r SaidReader) error {
	in, err := r.Read(ctx, ev)
	if err != nil {
		return fmt.Errorf("read delivery %s: %w", ev.DeliveryID, err)
	}
	pre, err := s.ahead(ctx, in)
	if err != nil {
		return err
	}
	out, err := s.saidTx(ctx, ev, in, pre)
	var unread *unreadStart
	for i := 0; i < raceTries && errors.As(err, &unread); i++ {
		if pre.start, err = s.saidStart(ctx, *unread); err == nil {
			out, err = s.saidTx(ctx, ev, in, pre)
		}
	}
	var first *answerFirst
	if errors.As(err, &first) {
		out, err = s.answered(ctx, ev, in, pre, first)
	}
	if err != nil {
		return fmt.Errorf("route delivery %s: %w", ev.DeliveryID, err)
	}
	s.committed(context.WithoutCancel(ctx), out)
	return nil
}

// committed acts on what a route did once its transaction committed: the effects, the line handed to its task's
// session, the line that started a task, and the cards that show its people what it decided.
func (s *Service) committed(ctx context.Context, out routed) {
	s.d.Stop(ctx, out.effects)
	if out.heard != nil && s.d.Hands != nil {
		s.d.Hands.HandHeld(ctx, out.heard.task, out.heard.line)
	}
	if line := cmp.Or(out.started, out.answered); line != nil && s.d.Seen != nil {
		s.d.Seen.Saw(ctx, line.task, line.line)
	}
	s.showLines(ctx, out.lines)
	if s.d.Cards == nil {
		return
	}
	for _, c := range out.cards {
		s.d.Cards.Show(ctx, c)
	}
}

// saidTx claims, routes and finishes a kept delivery in one transaction, so of two replicas one does.
func (s *Service) saidTx(ctx context.Context, ev domain.InboundEvent, in domain.Inbound, pre read) (routed, error) {
	var out routed
	err := s.d.Said.InSaidTx(ctx, func(tx Tx) error {
		again, err := tx.ReclaimInbound(ctx, ev.Source, ev.DeliveryID, domain.UnreadDelivery)
		if err != nil || !again {
			return err //nolint:wrapcheck // the store names the delivery
		}
		if out, err = s.routeIn(ctx, tx, in, pre); err != nil {
			return err
		}
		return tx.FinishInbound(ctx, ev.Source, ev.DeliveryID, out.outcome)
	})
	return out, err //nolint:wrapcheck // the caller names the delivery
}

// read is what a route reads before its transaction, which holds a connection: whether the writer is a person of moor,
// the repositories the organisation allows, the start of the thread's task once a route asked for it, and whether the
// answer road refused the line.
type read struct {
	known   bool
	allowed []domain.Repo
	start   *saidStart
	// steer sends a thread's line to its task as a steer, never as an answer: the answer road refused it.
	steer bool
}

// saidStart is the start of a thread's task on repo for by, read before the transaction: its number, and the task config
// with each read the start makes done.
type saidStart struct {
	repo  domain.Repo
	by    domain.Person
	id    domain.TaskID
	tasks task.Config
	// thread says the start is a thread's, on no repository of its own, which may reach each of among, none for a channel no
	// repository names, and is told names, the repositories with settings in moor, then.
	thread bool
	among  []domain.Repo
	names  []domain.Repo
}

// unreadStart is a route that must start its thread's task on repo for by and was not given that start, since its thread
// changed between the read before the transaction and the transaction: the transaction ends before it claims anything,
// the start is read with none open, and the route runs again.
type unreadStart struct {
	repo   domain.Repo
	by     domain.Person
	thread bool
	among  []domain.Repo
}

// startOf is the start route makes for by.
func startOf(route domain.Route, by domain.Person) unreadStart {
	return unreadStart{repo: route.Repo, by: by, thread: route.Kind == domain.RouteThread, among: route.Choices}
}

func (u *unreadStart) Error() string { return "the start on " + u.repo.String() + " was not read" }

func (s *Service) saidStart(ctx context.Context, u unreadStart) (*saidStart, error) {
	id, err := s.d.Numbers.NextTaskID(ctx)
	if err != nil {
		return nil, fmt.Errorf("task number: %w", err)
	}
	st := &saidStart{repo: u.repo, by: u.by, id: id, tasks: pinAmong(ctx, s.pinned(ctx, u.repo, u.by, id, ""), s.d.Config.PromptForge, u.among), thread: u.thread, among: u.among}
	if u.thread && len(u.among) == 0 && s.d.Settled != nil {
		if st.names, err = s.d.Settled.RepoSpecRepos(ctx); err != nil {
			return nil, fmt.Errorf("repositories with settings: %w", err)
		}
	}
	return st, nil
}

// ahead reads, with no transaction open, what the route of in reads: the writer, the allowed repositories, and the start
// the route makes on the thread's row as it is now, so the transaction that claims the thread starts its task at once.
func (s *Service) ahead(ctx context.Context, in domain.Inbound) (read, error) {
	pre, err := s.known(ctx, in)
	if err != nil {
		return pre, err
	}
	pre.start, err = s.startAhead(ctx, in, pre)
	return pre, err
}

// startAhead reads the start the route of in makes on its thread's row as it is now, nil when that route starts nothing.
func (s *Service) startAhead(ctx context.Context, in domain.Inbound, pre read) (*saidStart, error) {
	k, ok := threadKeyOf(in)
	if !ok || s.d.Threads == nil {
		return nil, nil
	}
	th, found, err := s.d.Threads.Thread(ctx, k)
	if err != nil {
		return nil, fmt.Errorf("read the thread: %w", err)
	}
	route, by := routeOn(in, pre, threadOf(th, found))
	if route = s.homed(route); !route.Kind.Starts() {
		return nil, nil
	}
	return s.saidStart(ctx, startOf(route, by))
}

func (s *Service) known(ctx context.Context, in domain.Inbound) (read, error) {
	pre := read{known: true}
	if in.Said != nil && in.Said.By != "" && s.d.Known != nil {
		known, err := s.d.Known(ctx, in.Said.By)
		if err != nil {
			return pre, fmt.Errorf("look up person %s: %w", in.Said.By, err)
		}
		pre.known = known
	}
	if in.Pick != nil && s.d.Allowed != nil {
		allowed, err := s.d.Allowed.Allowed(ctx)
		if err != nil {
			return pre, fmt.Errorf("allowed repositories: %w", err)
		}
		pre.allowed = allowed
	}
	return pre, nil
}

// routed is what a route did: the delivery's outcome, the effects to act on after the commit, the line to hand to the
// task's session, the line that started a task, the cards to show the surface's people once committed, and why a start
// was not made.
type routed struct {
	outcome string
	effects []task.Effect
	heard   *heardLine
	started *heardLine
	// answered is the line that answered the question its task waited on: it gets the surface's eyes and is typed to no
	// one, since the answer was.
	answered *heardLine
	cards    []domain.Card
	// lines are the tasks whose thread line the route changed.
	lines   []domain.Task
	refused refused
}

func (s *Service) routeIn(ctx context.Context, tx Tx, in domain.Inbound, pre read) (routed, error) {
	switch {
	case in.Said != nil:
		return s.routeSaid(ctx, tx, in, pre)
	case in.Pick != nil:
		return s.routePick(ctx, tx, in, pre)
	}
	return routed{outcome: in.Ignored}, nil
}
