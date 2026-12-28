package inbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// Cards shows a chat surface's person what a route decided, once its transaction committed: the question which
// repository, the status of a start, and a note to one person. A card that cannot be shown costs the route nothing, so
// Show reports nothing back.
type Cards interface {
	Show(ctx context.Context, c domain.Card)
}

// refused is why moor did not start a task a person asked for, as they read it, and the agent key it lacks when that is why.
type refused struct{ why, key string }

func askCard(k domain.ThreadKey, starter string, choices []domain.Repo) domain.Card {
	return domain.Card{Kind: domain.CardAsk, Thread: k, Starter: starter, Choices: choices}
}

func noteCard(k domain.ThreadKey, who, text string) domain.Card {
	return domain.Card{Kind: domain.CardNote, Thread: k, Who: who, Text: text}
}

// lackedKey is the agent key a refused start lacks, empty for any other refusal.
func lackedKey(err error) string {
	var key *domain.MissingKeyError
	if errors.As(err, &key) {
		return key.Key
	}
	return ""
}

// routePick starts a waiting thread's task on the repository its starter picked. Anyone else's press, or a press after
// the start, starts nothing, and the presser is told why, in a note only they read. A start moor refuses is told them too.
func (s *Service) routePick(ctx context.Context, tx Tx, in domain.Inbound, pre read) (routed, error) {
	k, _ := threadKeyOf(in)
	th, found, err := tx.Thread(ctx, k)
	if err != nil {
		return routed{}, fmt.Errorf("read the thread: %w", err)
	}
	route, by := routeOn(in, pre, threadOf(th, found))
	if route.Kind == domain.RouteRefuse {
		return routed{outcome: "refused: " + route.Why, cards: pickNote(k, *in.Pick, route, found)}, nil
	}
	st, err := pre.ready(route, by)
	if err != nil {
		return routed{}, err
	}
	out, err := s.startThread(ctx, tx, opening{key: k, by: by, delivery: in.DeliveryID, start: st}, route.Repo, *th.Line)
	return toldNotStarted(out, k, in.Pick.Who), err
}

// toldNotStarted adds to the cards of a start moor refused the note to who asked for it, in a note only they read: why
// it did not start and, for a missing agent key, where to add it. A start that was made, or any other error, gets none.
// A press and a mention take this one road.
func toldNotStarted(out routed, k domain.ThreadKey, who string) routed {
	if out.refused.why == "" {
		return out
	}
	note := noteCard(k, who, "Not started: "+out.refused.why)
	note.Key = out.refused.key
	out.cards = append(out.cards, note)
	return out
}

// pickNote is what a refused press says to the presser: that only the starter picks, or that moor takes no requests from
// them. A press with no thread asking, or one after the start, says nothing, since the card already shows the start.
func pickNote(k domain.ThreadKey, p domain.Pick, route domain.Route, found bool) []domain.Card {
	if route.Why != domain.SaidNotMember && (!found || route.Task != "") {
		return nil
	}
	return []domain.Card{noteCard(k, p.Who, route.Why)}
}
