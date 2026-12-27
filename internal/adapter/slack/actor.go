package slack

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// fromElsewhere is why moor takes nothing from a person of another workspace, or from anyone in a Slack Connect channel.
const fromElsewhere = "a Slack Connect channel or a person from another workspace"

// unchecked is the refusal of an actor no lookup made, which no reader should hand on.
const unchecked = "a person moor did not look up"

// where is the place a person acted in, as the payload names it: who, in which channel, and the workspaces it gives.
// Team is the workspace the act was made in and userTeam the person's own, each empty when the payload gives none.
// Shared is the payload's own word that the channel is a Slack Connect channel.
type where struct {
	user, channel  string
	team, userTeam string
	shared         bool
}

// actor is a Slack person and the channel they acted in, as actorIn found them. Only actorIn makes one that names a
// person, and the zero actor refuses, so a reader that skips the check has no person to hand to the inbound layer.
type actor struct {
	who     account
	ch      channelInfo
	refused string
	checked bool
}

// actorIn is moor's one answer to whether a Slack person may act in a channel. A mention, a line in a task's thread, a
// pick of a repository and a press of a proposal's button each read their person through it.
func (l lookups) actorIn(ctx context.Context, w where) (actor, error) {
	who, err := l.account(ctx, w.user)
	if err != nil {
		return actor{}, err
	}
	ch, err := l.channel(ctx, w.channel)
	if err != nil {
		return actor{}, err
	}
	return actor{who: who, ch: ch, refused: refusal(who, ch, w), checked: true}, nil
}

// refusal is why moor takes nothing from the actor here, empty when it takes what they did.
func (a actor) refusal() string {
	if !a.checked {
		return unchecked
	}
	return a.refused
}

// person is the actor's email when moor takes what they did here, and empty when it does not.
func (a actor) person() domain.Person {
	if a.refusal() != "" {
		return ""
	}
	return a.who.person
}

// refusal is why moor takes nothing from this person in this channel, or empty when it takes it: a Slack Connect
// channel, a workspace other than the one the act was made in, a channel kind moor does not read, then the person.
func refusal(who account, ch channelInfo, w where) string {
	switch {
	case ch.shared || w.shared, w.team != "" && w.userTeam != "" && w.team != w.userTeam:
		return fromElsewhere
	case ch.private && !takesPrivateChannels:
		return "a private channel"
	}
	return who.refused()
}

// refused is the owner's answer to whose email counts: a workspace member, no guest, not deactivated, with an email
// Slack marks confirmed. Slack's user page does not say when is_email_confirmed is left out, so absent is unconfirmed.
func (a account) refused() string {
	switch {
	case a.stranger:
		return fromElsewhere
	case a.guest:
		return "a guest account"
	case a.deleted:
		return "a deactivated account"
	case a.person == "":
		return "an account with no email"
	case !a.confirmed:
		return "an email Slack has not confirmed"
	}
	return ""
}
