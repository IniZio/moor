package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A portal on a database that signed people in through GitHub until it moved to OpenID: kai signed in as GitHub 1234
// back then, so the people row exists and nothing links GitHub 1234 to github.com/1234. Now kai signs in as their
// email and connects that same GitHub account from Your keys.
func TestAnOpenIDPersonConnectsTheGitHubAccountTheyOnceSignedInWith(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	a.exec("INSERT INTO people (forge_host, forge_user_id, login, name, updated_at) VALUES ('github.com', '1234', 'kai', 'Kai', now() - interval '20 days')")
	to, cookie := a.beginConnect("kai@example.com")
	gh.approve(t, to, kaiAtGitHub, "code-1")
	done := a.finishConnect("kai@example.com", cookie, stateOf(t, to), "code-1")
	back := done.header.Get("Location")
	page := a.do(get("kai@example.com", back))
	t.Logf("callback %d to %q; Your keys says taken=%v", done.code, back, page.code == http.StatusOK && strings.Contains(page.body, msgTakenAccount))
	who, _, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"})
	t.Logf("a comment by GitHub 1234 is now %q's", who)
	if back != "/settings/keys" || who != "kai@example.com" {
		t.Fatalf("kai could not connect their own GitHub account; the link stays with %q", who)
	}
}
