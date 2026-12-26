package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var kaiOnGitHub = domain.Account{Surface: domain.SurfaceGitHub, ID: "1234", Login: "kai"}

func gitHubRow(t *testing.T, g gitHubView) string {
	t.Helper()
	return htmlOf(t, yourGitHub(g))
}

func TestYourKeysOffersToConnectGitHubWhenNoAccountIsLinked(t *testing.T) {
	t.Parallel()
	html := gitHubRow(t, gitHubView{Offer: connectPath + "?return=%2Fsettings%2Fkeys"})
	for _, want := range []string{`id="your-github"`, "Not connected", `href="/connect/github?return=%2Fsettings%2Fkeys"`, ">Connect<"} {
		if !strings.Contains(html, want) {
			t.Errorf("the row lacks %q: %s", want, html)
		}
	}
	if strings.Contains(html, "Disconnect") {
		t.Errorf("a row with no account offers a disconnect: %s", html)
	}
}

func TestYourKeysNamesTheConnectedAccountAndOffersToDisconnectIt(t *testing.T) {
	t.Parallel()
	html := gitHubRow(t, gitHubView{Accounts: []domain.Account{kaiOnGitHub}, Offer: connectPath})
	for _, want := range []string{"@kai", `hx-delete="/api/me/github/1234"`, "Disconnect"} {
		if !strings.Contains(html, want) {
			t.Errorf("the row lacks %q: %s", want, html)
		}
	}
	if strings.Contains(html, "Not connected") {
		t.Errorf("a connected row says it is not: %s", html)
	}
}

func TestYourKeysSaysConnectingIsNotSetUpAndLinksNowhere(t *testing.T) {
	t.Parallel()
	html := gitHubRow(t, gitHubView{})
	if !strings.Contains(html, "Not set up on this portal") {
		t.Errorf("the row does not say so: %s", html)
	}
	for _, bad := range []string{"/connect/github", "Connect<", "hx-delete", "<a "} {
		if strings.Contains(html, bad) {
			t.Errorf("an unavailable row holds %q: %s", bad, html)
		}
	}
}

func TestAPersonSignedInWithGitHubSeesTheAccountTheySignedInWithAndNothingToChange(t *testing.T) {
	t.Parallel()
	html := gitHubRow(t, gitHubView{Accounts: []domain.Account{kaiOnGitHub}, SignedIn: true})
	if !strings.Contains(html, "@kai") || !strings.Contains(html, "Connected through sign-in") {
		t.Errorf("the row does not name the account they signed in with: %s", html)
	}
	for _, bad := range []string{"Disconnect", "hx-delete", "/connect/github", "Connect<"} {
		if strings.Contains(html, bad) {
			t.Errorf("a person who is their account can change it: %q in %s", bad, html)
		}
	}
}

func TestEachLinkedAccountIsItsOwnRow(t *testing.T) {
	t.Parallel()
	work := domain.Account{Surface: domain.SurfaceGitHub, ID: "99", Login: "kai-work"}
	html := gitHubRow(t, gitHubView{Accounts: []domain.Account{kaiOnGitHub, work}, Offer: connectPath})
	if n := strings.Count(html, "<tr data-account="); n != 2 {
		t.Errorf("%d rows, want 2: %s", n, html)
	}
	if !strings.Contains(html, "@kai-work") || !strings.Contains(html, `hx-delete="/api/me/github/99"`) {
		t.Errorf("the second account is missing: %s", html)
	}
}
