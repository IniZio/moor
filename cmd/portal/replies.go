package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

// surface is a place a person mentions moor: replies go there, and the eyes go on the mention.
type surface interface {
	Reply(ctx context.Context, r domain.Reply) (domain.Posted, error)
	Acknowledge(ctx context.Context, o domain.Origin) error
}

// surfaces are the places a person mentions moor, by the Origin.Surface of their line.
type surfaces struct {
	github surface
	slack  surface
}

func (s surfaces) of(o domain.Origin) surface {
	if o.Surface == domain.SurfaceSlack {
		return s.slack
	}
	return s.github
}

// portalSurfaces are GitHub as the App the settings hold, and Slack as the bot whose token is the organisation secret
// slack, read only when a reply or the eyes go to Slack. A claim's age is the database's clock.
func portalSurfaces(g *githubApp, botToken func(context.Context) (string, error), claims slack.Claims) surfaces {
	return surfaces{
		github: githubSurface{g},
		slack:  &slack.Replier{Client: slack.Client{API: slack.API, HTTP: &http.Client{Timeout: slackTimeout}, Token: botToken}, Claims: claims},
	}
}

// githubSurface is GitHub as the App the settings hold when it posts.
type githubSurface struct{ g *githubApp }

func (s githubSurface) Reply(ctx context.Context, rep domain.Reply) (domain.Posted, error) {
	a, err := s.g.adapter(ctx)
	if err != nil {
		return domain.Posted{}, err
	}
	at, err := a.Reply(ctx, rep)
	if err != nil {
		return domain.Posted{}, fmt.Errorf("reply: %w", err)
	}
	return domain.Posted{At: at}, nil
}

func (s githubSurface) Acknowledge(ctx context.Context, o domain.Origin) error {
	a, err := s.g.adapter(ctx)
	if err != nil {
		return err
	}
	return a.Acknowledge(ctx, o) //nolint:wrapcheck // the adapter names the comment
}

// replier posts each reply on the surface its mention was written on.
type replier struct{ at surfaces }

func (r replier) Reply(ctx context.Context, rep domain.Reply) (domain.Posted, error) {
	return r.at.of(rep.To).Reply(ctx, rep) //nolint:wrapcheck // each surface words its own failure
}

// heardHands hands a line heard outside moor to its session, and puts the eyes on the message it came from, on its
// surface. A line that started a task gets the eyes too. The eyes run off the caller and block nothing: a failure is
// logged.
type heardHands struct {
	inbound.Hands
	at    surfaces
	show  func(ctx context.Context, fn func(context.Context))
	links surfaceLinks
}

func (h heardHands) HandHeld(ctx context.Context, id domain.TaskID, d domain.MessageData) {
	h.Hands.HandHeld(ctx, id, d)
	h.Saw(ctx, id, d)
}

func (h heardHands) Saw(ctx context.Context, id domain.TaskID, d domain.MessageData) {
	if d.Origin == nil {
		return
	}
	o := *d.Origin
	h.show(ctx, func(ctx context.Context) {
		if err := h.at.of(o).Acknowledge(ctx, o); err != nil {
			if h.links != nil {
				keepScopeFault(ctx, h.links, "Slack eyes are not put on mentions: ", err)
			}
			slog.Warn("acknowledge a mention", "task", id, "surface", o.Surface, "message", o.URL, "error", err)
		}
	})
}

// turnTasks is the task service a machine reports to, which hands a turn's end recorded just now to the replies.
type turnTasks struct {
	*task.Service
	replies *conversation.Replies
	g       *githubApp
}

func (t turnTasks) Report(ctx context.Context, id domain.TaskID, r task.Report) (task.Outcome, error) {
	out, err := t.Service.Report(ctx, id, r)
	if end, ok := conversation.TurnRecorded(r, out); err == nil && ok {
		t.g.show(ctx, func(ctx context.Context) { t.replies.TurnEnded(ctx, id, end) })
	}
	return out, err //nolint:wrapcheck // the machine branches on the task service's own errors
}
