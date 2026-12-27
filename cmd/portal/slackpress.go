package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/web"
)

// pressing is next with each press of a proposal's button decided before the pass routes it, outside the pass's
// transaction; the pass keeps what the press came to as the delivery's outcome. A reader that is not Slack's is next.
func (c *askCards) pressing(next inbound.SaidReader) inbound.SaidReader {
	kept, ok := next.(keptEnvelopes)
	if !ok {
		return next
	}
	return pressReader{kept: kept, cards: c}
}

type pressReader struct {
	kept  keptEnvelopes
	cards *askCards
}

func (p pressReader) Read(ctx context.Context, ev domain.InboundEvent) (domain.Inbound, error) {
	var env slack.Envelope
	if json.Unmarshal(ev.Body, &env) != nil {
		return p.kept.Read(ctx, ev)
	}
	d, ok, err := p.kept.r.ReadDecide(ctx, env)
	switch {
	case err != nil:
		return domain.Inbound{}, err //nolint:wrapcheck // the adapter names what it read
	case !ok:
		return p.kept.Read(ctx, ev)
	}
	outcome, err := p.cards.press(ctx, ev.DeliveryID, d)
	return domain.Inbound{Source: slack.Source, DeliveryID: ev.DeliveryID, Event: env.Type, Ignored: outcome}, err
}

// press decides one press once, on any replica: a press whose decision failed is freed for the next pass.
func (c *askCards) press(ctx context.Context, delivery string, d slack.Decide) (string, error) {
	won, err := c.store.ClaimPress(ctx, delivery)
	if err != nil || !won {
		return "ignored: another pass decided this press", err //nolint:wrapcheck // the store names the claim
	}
	outcome, err := c.decide(ctx, d)
	if err != nil {
		return "", errors.Join(err, c.store.ReleasePress(ctx, delivery))
	}
	return outcome, nil
}

// decide checks a press in order, all here and none on the card: the presser is a person moor knows, as a said line's
// writer is; the press is on the card kept for that ask in its task's thread; an open proposal may still be decided on
// that card. Then it answers as the run page does, as the presser. A refused answer is whispered in the page's words, and
// the card is shown again as the stored ask now is.
func (c *askCards) decide(ctx context.Context, d slack.Decide) (string, error) {
	if why, err := c.presserRefusal(ctx, d); err != nil || why != "" {
		if err == nil {
			c.whisper(ctx, d, why)
		}
		return "refused: " + why, err
	}
	t, a, ok, err := c.pressedCard(ctx, d)
	if err != nil || !ok {
		return "ignored: a press on no card of its proposal", err
	}
	if !c.onItsCard(ctx, d, t, a) {
		return "refused: the proposal is decided in moor, not on its card", nil
	}
	return c.answer(ctx, d, t, a)
}

// errAnsweredAlready is the refusal of a press on a proposal another press is deciding, in the answer route's words.
var errAnsweredAlready = fmt.Errorf("%w: answered already", domain.ErrRefused)

// answer answers the proposal a of t as the presser, through the run page's answer route. One press at a time answers
// a proposal, on any replica: an Apply saves its version before it keeps its answer, so a second press at once must not
// reach the route. A press whose answer failed frees the proposal for the next.
func (c *askCards) answer(ctx context.Context, d slack.Decide, t domain.Task, a domain.Ask) (string, error) {
	key := "ask " + cardKey(t.ID, a.ID)
	won, err := c.store.ClaimPress(ctx, key)
	switch {
	case err != nil:
		return "", err //nolint:wrapcheck // the store names the claim
	case !won:
		return c.refused(ctx, d, a, errAnsweredAlready), nil
	}
	got, err := c.decider.Answer(ctx, t.ID, a.ID, d.Answer, d.Person, domain.Sight{})
	switch {
	case errors.Is(err, domain.ErrRefused):
		return c.refused(ctx, d, got, err), nil
	case err != nil:
		return "", errors.Join(err, c.store.ReleasePress(ctx, key))
	}
	return "decided: " + d.Answer, nil
}

// onItsCard tells whether the press answers Apply or Drop on a proposal its card may decide: the server decides that
// again from the stored ask, whatever the card showed. A proposal decided already goes on to the answer, which refuses
// it in the page's words.
func (c *askCards) onItsCard(ctx context.Context, d slack.Decide, t domain.Task, a domain.Ask) bool {
	if d.Answer != domain.ApplyAnswer && d.Answer != domain.DropAnswer {
		return false
	}
	return !a.Open() || c.card(ctx, t, a).Buttons()
}

// refused tells the presser why their answer was refused, in the page's words, and shows the card again as the stored
// ask now is.
func (c *askCards) refused(ctx context.Context, d slack.Decide, got domain.Ask, err error) string {
	c.whisper(ctx, d, pressRefusal(got, err))
	if err := c.edit(ctx, d.At, d.Task, d.Ask); err != nil {
		slog.WarnContext(ctx, "slack: show a proposal's card again", "task", d.Task, "ask", d.Ask, "err", err)
	}
	return "refused: " + err.Error()
}

// presserRefusal is why moor takes no press from the presser, empty when it takes it: Slack's own checks, then an email
// moor knows.
func (c *askCards) presserRefusal(ctx context.Context, d slack.Decide) (string, error) {
	if d.Refused != "" || d.Person == "" {
		return domain.SaidNotMember, nil
	}
	known, err := c.known(ctx, d.Person)
	if err != nil || !known {
		return domain.SaidNotMember, err
	}
	return "", nil
}

// pressedCard is the task and the stored ask the press names, when it was made on the card kept for that ask in the
// task's own thread; false for a value replayed on any other message or channel.
func (c *askCards) pressedCard(ctx context.Context, d slack.Decide) (domain.Task, domain.Ask, bool, error) {
	k, _, found, err := c.store.ThreadOfTask(ctx, d.Task)
	if err != nil || !found || k.Surface != string(slack.Source) || k.Ref != d.Thread() {
		return domain.Task{}, domain.Ask{}, false, err //nolint:wrapcheck // the store names the task
	}
	row, found, err := c.store.AskCard(ctx, cardKey(d.Task, d.Ask))
	if err != nil || !found || row.At == "" || row.At == domain.ClaimLostMark || row.At != d.Message {
		return domain.Task{}, domain.Ask{}, false, err //nolint:wrapcheck // the store names the claim
	}
	t, a, err := c.load(ctx, d.Task, d.Ask)
	return t, a, err == nil, err
}

func (c *askCards) whisper(ctx context.Context, d slack.Decide, note string) {
	if err := c.poster.Whisper(ctx, d.At, d.User, note); err != nil {
		slog.WarnContext(ctx, "slack: whisper to a presser", "user", d.User, "err", err)
	}
}

// pressRefusal is what a refused press tells its presser: the page's line for an Apply gone stale, or the refusal's own
// reason.
func pressRefusal(a domain.Ask, err error) string {
	if a.Answer == domain.StaleAnswer && a.Spec != nil {
		return web.StaleLine(a)
	}
	why := err.Error()
	if _, after, found := strings.Cut(why, domain.ErrRefused.Error()+": "); found {
		why = after
	}
	r, n := utf8.DecodeRuneInString(why)
	return string(unicode.ToUpper(r)) + strings.TrimSuffix(why[n:], ".") + "."
}
