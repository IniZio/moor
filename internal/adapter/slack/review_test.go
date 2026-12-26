package slack_test

import (
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// A word a prompt often starts with, equal to an allowed repository's short name, starts on that repository even in a
// channel whose settings name another one.
func TestReviewACommonFirstWordOverridesTheChannelsRepository(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	docs := domain.Repo{Host: "github.com", Path: "oursky/docs"}
	r := settings()
	r.allowed = append(r.allowed, docs)
	s := mustSaid(t, readerOn(f, r), callback("EvR1", mentionOf("docs fix the typo on the login page")))
	if route := domain.RouteSaid(nil, s); route.Kind == domain.RouteStart && route.Repo == docs {
		t.Errorf("in #shop, which names %v, the prompt starts on %v", shopWeb, docs)
	}
}

// users.info marks a deactivated account deleted; the reader takes it as a person all the same.
func TestReviewADeactivatedAccountIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddUser(slacktest.User{ID: "U0GONE", Name: "gone", Email: "gone@example.com", Deleted: true})
	ev := mentionOf("shop-web fix it")
	ev["user"] = "U0GONE"
	s := mustSaid(t, readerOn(f, settings()), callback("EvR2", ev))
	if s.Refused == "" {
		t.Errorf("a deactivated account is taken as %q, want a refusal", s.By)
	}
}
