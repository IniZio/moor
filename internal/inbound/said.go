package inbound

import (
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
	if err == nil || ctx.Err() != nil {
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
	var out routed
	err = s.d.Said.InSaidTx(ctx, func(tx SaidTx) error {
		again, err := tx.ReclaimInbound(ctx, ev.Source, ev.DeliveryID, domain.UnreadDelivery)
		if err != nil || !again {
			return err //nolint:wrapcheck // the store names the delivery
		}
		if out, err = s.routeIn(ctx, tx, in, pre); err != nil {
			return err
		}
		return tx.FinishInbound(ctx, ev.Source, ev.DeliveryID, out.outcome)
	})
	if err != nil {
		return fmt.Errorf("route delivery %s: %w", ev.DeliveryID, err)
	}
	s.committed(context.WithoutCancel(ctx), out)
	return nil
}

// committed acts on what a route did once its transaction committed: the effects, the line handed to its task's
// session, and the line that started a task.
func (s *Service) committed(ctx context.Context, out routed) {
	s.d.Stop(ctx, out.effects)
	if out.heard != nil && s.d.Hands != nil {
		s.d.Hands.HandHeld(ctx, out.heard.task, out.heard.line)
	}
	if out.started != nil && s.d.Seen != nil {
		s.d.Seen.Saw(ctx, out.started.task, out.started.line)
	}
}

// read is what a route reads before its transaction, which holds a connection: whether the writer is a person of moor
// and the repositories the organisation allows.
type read struct {
	known   bool
	allowed []domain.Repo
}

func (s *Service) ahead(ctx context.Context, in domain.Inbound) (read, error) {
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
// task's session, and the line that started a task.
type routed struct {
	outcome string
	effects []task.Effect
	heard   *heardLine
	started *heardLine
}

func (s *Service) routeIn(ctx context.Context, tx SaidTx, in domain.Inbound, pre read) (routed, error) {
	switch {
	case in.Said != nil:
		return s.routeSaid(ctx, tx, in, pre.known)
	case in.Pick != nil:
		return s.routePick(ctx, tx, in, pre.allowed)
	}
	return routed{outcome: in.Ignored}, nil
}
