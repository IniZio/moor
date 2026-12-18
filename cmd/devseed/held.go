package main

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// The held scenes are lines a person typed that wait for the agent: before it started, while a dialog was open, one
// that went in since, and one the task ended on before it went in.
var (
	heldQueued = scene{
		by: "Mia", repo: "example-org/shop-api", prompt: "Upgrade Node to 22 in the CI images", ago: 40 * time.Second,
		then: steps(heldSay("held-q", "Skip the legacy package.", domain.HeldStart)),
	}
	heldMidTurn = scene{
		by: "Mia", repo: "example-org/shop-api", prompt: "Upgrade Node to 22 in the CI images", ago: 3 * time.Minute, setUp: true,
		then: steps(say(domain.RoleAgent, "Looking for every place the Node version is pinned."), heldSay("held-d", "Skip the legacy package.", domain.HeldScreen)),
	}
	heldOut = scene{
		by: "Mia", repo: "example-org/shop-api", prompt: "Upgrade Node to 22 in the CI images", ago: 4 * time.Minute, setUp: true,
		then: steps(heldSay("held-o", "Skip the legacy package.", domain.HeldStart), lineOut("held-o"), say(domain.RoleAgent, "Leaving the legacy package on Node 20.")),
	}
	heldEnded = scene{
		by: "Mia", repo: "example-org/shop-api", prompt: "Upgrade Node to 22 in the CI images", ago: 12 * time.Minute, setUp: true,
		then: steps(say(domain.RoleAgent, "Looking for every place the Node version is pinned."), heldSay("held-e", "Skip the legacy package.", domain.HeldScreen), cancelled),
	}
	heldScenes = []scene{heldEnded, heldOut, heldMidTurn, heldQueued}
)

// heldSay is Mia's line that the runner holds for what waits names, under the id the note of its going in names.
func heldSay(id, text, waits string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(15 * time.Second)
		d := domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: text, Source: domain.SourceTyped, ID: id + "-" + string(s.id), Held: waits}
		return s.appendRow(ctx, domain.KindMessage, d)
	}
}

// lineOut is the runner's note that the held line of id went in.
func lineOut(id string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(20 * time.Second)
		return s.appendNote(ctx, domain.NoteText(domain.PhaseLineOut, id+"-"+string(s.id)))
	}
}
