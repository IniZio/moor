package inbound

import (
	"context"
	"fmt"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

// startsWhenConnected is the owner's answer to whether a mention that waited for its writer to connect their account,
// or set their key, starts once they have, with no second ask: yes. Return false and Resume starts nothing.
func startsWhenConnected() bool { return true }

// Resume starts the task a mention waited to start, once its writer connected their account or set their key, when by,
// the signed-in person, asks. Comment id on repo is read again now, with its writer's permission and the person the
// writer's account is linked to, and MayStart decides as it did for the delivery: a comment gone or no longer naming the
// App, a writer who cannot write now, a bot's comment, or a comment by an account linked to anyone but by starts nothing,
// and the result's Reason says why. The stored delivery is taken back from its waiting outcome, so of two resumes, or a
// resume and a redelivery, one starts it. The result names the delivery it took back.
func (s *Service) Resume(ctx context.Context, by domain.Person, source domain.EventSource, repo domain.Repo, id int64) (domain.InboundResult, error) {
	if !startsWhenConnected() {
		return domain.InboundResult{Outcome: "a waiting mention starts only when it is written again"}, nil
	}
	c, found, err := s.d.Comments.Comment(ctx, repo, id)
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("read comment %d of %s: %w", id, repo, err)
	}
	if !found {
		return domain.InboundResult{Reason: domain.StartGone}, nil
	}
	st := s.writer(ctx, c)
	if st.err != nil {
		return domain.InboundResult{}, st.err
	}
	if why := c.MayStart(st.by, st.linked, by); why != domain.StartMay {
		return domain.InboundResult{Reason: why}, nil
	}
	in := domain.Inbound{Source: source, Comment: &c}
	res, err := s.racedTx(ctx, in, &st, func(tx Tx, st *starting) (mentioned, error) { return s.resume(ctx, tx, in, st) })
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("resume comment %d: %w", id, err)
	}
	return res, nil
}

func (s *Service) resume(ctx context.Context, tx Tx, in domain.Inbound, st *starting) (mentioned, error) {
	c := in.Comment
	delivery, outcome, found, err := tx.WaitingDelivery(ctx, in.Source, c.WaitMark())
	if err != nil {
		return mentioned{}, fmt.Errorf("find the delivery waiting on comment %d: %w", c.ID, err)
	}
	if !found {
		why := "no mention waits on comment " + strconv.FormatInt(c.ID, 10)
		return mentioned{res: domain.InboundResult{Outcome: why, Reason: domain.StartNotWaiting}}, nil
	}
	in.DeliveryID = delivery
	again, err := tx.ReclaimInbound(ctx, in.Source, delivery, outcome)
	if err != nil {
		return mentioned{}, fmt.Errorf("reclaim the delivery: %w", err)
	}
	out, err := s.seenMention(ctx, tx, in)
	if again {
		out, err = s.routeAndFinish(ctx, tx, in, st)
	}
	out.res.Delivery = delivery
	return out, err
}
