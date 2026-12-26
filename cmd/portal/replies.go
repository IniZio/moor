package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

// replier posts replies as the App the settings hold when it posts.
type replier struct{ g *githubApp }

func (r replier) Reply(ctx context.Context, rep domain.Reply) (string, error) {
	a, err := r.g.adapter(ctx)
	if err != nil {
		return "", err
	}
	at, err := a.Reply(ctx, rep)
	if err != nil {
		return "", fmt.Errorf("reply: %w", err)
	}
	return at, nil
}

// heardHands hands a line heard outside moor to its session, and puts the eyes on the comment it came from.
type heardHands struct {
	inbound.Hands
	g *githubApp
}

func (h heardHands) HandHeld(ctx context.Context, id domain.TaskID, d domain.MessageData) {
	h.Hands.HandHeld(ctx, id, d)
	if d.Origin == nil {
		return
	}
	o := *d.Origin
	h.g.show(ctx, func(ctx context.Context) {
		a, err := h.g.adapter(ctx)
		if err == nil {
			err = a.Acknowledge(ctx, o)
		}
		if err != nil {
			slog.Warn("acknowledge a mention", "task", id, "comment", o.URL, "error", err)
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
	if err == nil && conversation.TurnRecorded(r, out) {
		t.g.show(ctx, func(ctx context.Context) { t.replies.TurnEnded(ctx, id) })
	}
	return out, err //nolint:wrapcheck // the machine branches on the task service's own errors
}
