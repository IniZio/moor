package web

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// PushMessage is what a person's browser shows: a title, a line and the page it opens.
type PushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// PushSender delivers a message to every browser a person subscribed.
type PushSender interface {
	Send(ctx context.Context, p domain.Person, m PushMessage) error
}

// Notifier tells people of each ask made and each task ended, once, through send.
type Notifier struct {
	s    *server
	send PushSender
}

func NewNotifier(deps Deps, send PushSender) *Notifier {
	return &Notifier{s: &server{deps: deps}, send: send}
}

// Run tells people every interval until ctx ends.
func (n *Notifier) Run(ctx context.Context, every time.Duration) {
	for {
		if err := n.Once(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("notify", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Once tells people of what has not been told yet.
func (n *Notifier) Once(ctx context.Context) error {
	notices, err := n.s.deps.Notify.ClaimNotices(ctx)
	for _, c := range notices {
		t, err := n.s.deps.Tasks.Load(ctx, c.Task)
		if err != nil {
			continue
		}
		if c.Ask != nil {
			n.tellAsk(ctx, t, *c.Ask)
		} else if t.Ended() {
			n.tellEnd(ctx, t)
		}
	}
	return err //nolint:wrapcheck // the store names it
}

func (n *Notifier) tellEnd(ctx context.Context, t domain.Task) {
	aud, _, err := n.s.audience(ctx, []domain.Task{t})
	if err != nil {
		return
	}
	for _, p := range aud.Involved(t) {
		n.push(ctx, p, PushMessage{Title: taskTitle(t), Body: "ended: " + t.State.String(), URL: "/tasks/" + string(t.ID)})
	}
}

func (n *Notifier) tellAsk(ctx context.Context, t domain.Task, a domain.Ask) {
	if a.Kind == domain.AskQuestion && !a.Open() {
		return
	}
	aud, _, err := n.s.audience(ctx, []domain.Task{t})
	if err != nil {
		return
	}
	reach := aud.AskTo(t, a)
	for _, r := range reach.To {
		body := "asks: " + domain.FirstQuestion(a.Text)
		switch {
		case a.Spec != nil && a.Spec.File != "":
			body = "saved task change for you: " + domain.FirstLine(a.Text)
		case a.Spec != nil:
			body = "repository settings change for you: " + domain.FirstLine(a.Text)
		case a.Revert():
			body = "held-out lost, revert for you: " + a.Branch
		case a.Kind == domain.AskPropose:
			body = "home change for you: " + a.Branch
		case reach.Personal(r.Person):
			body = "asks you: " + domain.FirstQuestion(a.Text)
		}
		n.push(ctx, r.Person, PushMessage{Title: taskTitle(t) + " #" + string(t.ID), Body: body, URL: "/tasks/" + string(t.ID) + "#ask-" + strconv.FormatInt(a.ID, 10)})
	}
}

func (n *Notifier) push(ctx context.Context, p domain.Person, m PushMessage) {
	if err := n.send.Send(ctx, p, m); err != nil {
		slog.Warn("notify: push", "person", p, "err", err)
	}
}
