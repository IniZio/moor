package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// commentRig is the portal's webhook served over HTTP, so that the fake delivers comments to it the way GitHub does,
// with kai able to write to the shop and lee only to read it.
func commentRig(t *testing.T) (*hookRig, githubtest.Hook) {
	t.Helper()
	r := newHookRig(t, defaultHome())
	r.fake.SetApp("moor-app", "Moor App")
	r.fake.SetPermission("example-org/shop-web", "kai", "write")
	r.fake.SetPermission("example-org/shop-web", "lee", "read")
	srv := httptest.NewServer(r.handler)
	t.Cleanup(srv.Close)
	return r, githubtest.Hook{URL: srv.URL + "/hooks/github", Secret: hookSecret}
}

func (r *hookRig) stored(delivery string) (domain.InboundEvent, error) {
	r.t.Helper()
	_, db := r.tasks()
	ev, _, err := db.Inbound(context.Background(), github.Source, delivery)
	if err != nil {
		return ev, fmt.Errorf("delivery %s: %w", delivery, err)
	}
	return ev, nil
}

// checkRow holds what a delivery left: no row when want is empty, else a row with that outcome. It prints the row.
func (r *hookRig) checkRow(name, delivery, want string) {
	r.t.Helper()
	ev, err := r.stored(delivery)
	switch {
	case want == "" && !errors.Is(err, domain.ErrNotFound):
		r.t.Errorf("%s: left a row %+v (%v), want none", name, ev, err)
	case want != "" && (err != nil || ev.Outcome != want):
		r.t.Errorf("%s: row %+v (%v), want outcome %q", name, ev, err, want)
	}
	if err != nil {
		r.t.Logf("%-44s no row", name)
		return
	}
	r.t.Logf("%-44s row: event=%s action=%s outcome=%q", name, ev.Event, ev.Action, ev.Outcome)
}

// storedDeliveries counts the rows of inbound events.
func storedDeliveries(t *testing.T, dsn string) int {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM inbound_events").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOnlyACommentAddressedToTheBotLeavesARow(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	const bot = "@moor-app "
	created := r.fake.AddComment(githubtest.Comment{Repo: "example-org/shop-web", Number: 90, Author: "kai", Body: bot + "go"})
	plain := r.fake.AddComment(githubtest.Comment{Repo: "example-org/shop-web", Number: 90, Author: "kai", Body: "hi"})
	cases := []struct {
		name  string
		event githubtest.CommentEvent
		want  string // the outcome stored, empty for no row at all
	}{
		{"a writer's mention", githubtest.CommentEvent{Commenter: "kai", Body: bot + "add a test"}, unconnected("kai")},
		{"a mention inside a quote", githubtest.CommentEvent{Commenter: "kai", Body: "> " + bot + "add a test\n\nthanks"}, ""},
		{"a writer's mention on an issue", githubtest.CommentEvent{Commenter: "kai", Issue: true, Body: bot + "why does checkout fail?"}, unconnected("kai")},
		{"a mention by a reader", githubtest.CommentEvent{Commenter: "lee", Body: bot + "add a test"}, "ignored: lee cannot write to example-org/shop-web"},
		{"the bot's own comment", githubtest.CommentEvent{Commenter: githubtest.AppLogin, Body: "Done, " + bot + "again"}, ""},
		{"an edit of a comment that mentioned the bot", githubtest.CommentEvent{Action: "edited", Commenter: "kai", CommentID: created, Was: bot + "go", Body: bot + "go now"}, "ignored: a comment that was edited"},
		{"an edit of a comment that did not", githubtest.CommentEvent{Action: "edited", Commenter: "kai", CommentID: plain, Was: "hi", Body: bot + "go"}, ""},
		{"a comment with no mention", githubtest.CommentEvent{Commenter: "kai", Body: "looks good"}, ""},
	}
	for i, c := range cases {
		c.event.Repo, c.event.Number, c.event.DeliveryID = "example-org/shop-web", 90, "c-"+string(rune('a'+i))
		sent, err := r.fake.SendComment(hook, c.event)
		if err != nil || sent.Status != http.StatusAccepted {
			t.Fatalf("%s: delivery %v, status %d", c.name, err, sent.Status)
		}
		if c.want == unconnected("kai") {
			c.want = fmt.Sprintf("waiting: kai's GitHub account is not connected to moor (comment %d by GitHub user %d)", sent.CommentID, githubtest.UserID("kai"))
		}
		r.checkRow(c.name, sent.DeliveryID, c.want)
	}
	if n := storedDeliveries(t, r.dsn); n != 4 {
		t.Errorf("%d rows after eight comments, want 4", n)
	}
}

// unconnected stands for the outcome of an unconnected writer's mention, which names its comment.
func unconnected(login string) string { return "waiting: " + login }

// answered is what a portal said to a comment delivery.
type answered struct {
	Outcome   string `json:"outcome"`
	Duplicate bool   `json:"duplicate"`
}

// secondPortal is another portal on the rig's database, as a second replica is, and its webhook.
func secondPortal(t *testing.T, r *hookRig) githubtest.Hook {
	t.Helper()
	other, err := assemble(context.Background(), r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.close)
	srv := httptest.NewServer(other.handler)
	t.Cleanup(srv.Close)
	return githubtest.Hook{URL: srv.URL + "/hooks/github", Secret: hookSecret}
}

// sendAll delivers ev to every hook at once and gives what each answered.
func sendAll(t *testing.T, fake *githubtest.Fake, ev githubtest.CommentEvent, hooks ...githubtest.Hook) []answered {
	t.Helper()
	var wg sync.WaitGroup
	replies := make([]answered, len(hooks))
	for i, h := range hooks {
		wg.Go(func() {
			sent, err := fake.SendComment(h, ev)
			if err == nil && sent.Status == http.StatusAccepted {
				err = json.Unmarshal([]byte(sent.Reply), &replies[i])
			}
			if err != nil {
				t.Errorf("delivery %d: %v, status %d, answer %s", i, err, sent.Status, sent.Reply)
			}
		})
	}
	wg.Wait()
	return replies
}

func TestACommentDeliveredTwiceIsOneEventEvenOnTwoPortals(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	second := secondPortal(t, r)
	ev := githubtest.CommentEvent{Repo: "example-org/shop-web", Number: 90, Commenter: "kai", Body: "@moor-app add a test", DeliveryID: "same-guid"}
	first := sendAll(t, r.fake, ev, hook)
	if first[0].Duplicate {
		t.Fatalf("the first delivery was taken as a duplicate: %+v", first[0])
	}
	ev.CommentID = r.fake.Comments()[0].ID
	for i, got := range sendAll(t, r.fake, ev, hook, second, hook, second) {
		if !got.Duplicate {
			t.Errorf("redelivery %d was not told it was a duplicate: %+v", i, got)
		}
		t.Logf("redelivery %d to portal %d: duplicate=%v", i+1, i%2+1, got.Duplicate)
	}
	n := storedDeliveries(t, r.dsn)
	t.Logf("rows in inbound_events after five deliveries of one id to two portals: %d", n)
	if n != 1 {
		t.Errorf("%d rows after one comment delivered five times to two portals, want 1", n)
	}
}

func TestTwoPortalsHearingTheSameFirstDeliveryAtOnceStoreOneEvent(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	second := secondPortal(t, r)
	id := r.fake.AddComment(githubtest.Comment{Repo: "example-org/shop-web", Number: 90, Author: "kai", Body: "@moor-app add a test"})
	ev := githubtest.CommentEvent{Repo: "example-org/shop-web", Number: 90, Commenter: "kai", Body: "@moor-app add a test", CommentID: id, DeliveryID: "same-guid"}
	firsts := 0
	for _, got := range sendAll(t, r.fake, ev, hook, second) {
		if !got.Duplicate {
			firsts++
		}
	}
	t.Logf("portals that took the same delivery id as new, sent to both at once: %d", firsts)
	if firsts != 1 {
		t.Errorf("%d portals took the delivery as new, want exactly 1", firsts)
	}
	n := storedDeliveries(t, r.dsn)
	t.Logf("rows in inbound_events: %d", n)
	if n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}
