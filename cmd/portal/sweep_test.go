package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

func TestEndedSessionsAndUnfinishedSignInsAreSweptAndTheLastRevokesThePair(t *testing.T) {
	t.Parallel()
	gh := githubtest.NewForTest(t)
	clk := &testClock{t: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)}
	a := newApp(t, func(c *config) {
		c.signIn = signInConfig{mode: signInGitHub, clock: clk.Now, sweepEvery: 20 * time.Millisecond, github: github.IdentityConfig{
			ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL(),
		}}
		if err := c.signIn.check(); err != nil {
			t.Fatal(err)
		}
	})
	gh.SignInAs(mia)
	idle := newBrowser(t, a)
	idle.signIn("/")
	newBrowser(t, a).do(http.MethodGet, "/signin/start")
	clk.add(7 * 24 * time.Hour)
	gh.SignInAs(githubtest.User{ID: 1002, Login: "ana", Repositories: []string{"example-org/shop-web"}})
	busy := newBrowser(t, a)
	busy.signIn("/")
	eventually(t, "the sweep", func() bool {
		return rows(t, a, "SELECT count(*) FROM sign_in_sessions") == 1 && rows(t, a, "SELECT count(*) FROM sign_in_states") == 0
	})
	if len(gh.Revoked()) != 1 || rows(t, a, "SELECT count(*) FROM people WHERE tokens IS NOT NULL") != 1 {
		t.Errorf("the swept session's pair: revoked %v", gh.Revoked())
	}
	if code, me := busy.me(); code != http.StatusOK || me["login"] != "ana" {
		t.Errorf("the live session: %d %v", code, me)
	}
}
