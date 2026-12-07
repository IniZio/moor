package web

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func htmlOf(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	if err := c.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestATabStripMarksOnlyTheCurrentTab(t *testing.T) {
	t.Parallel()
	html := htmlOf(t, tabStrip("Settings", settingsTabList, "network"))
	if n := strings.Count(html, "aria-current"); n != 1 {
		t.Errorf("%d tabs are current, want 1: %s", n, html)
	}
	for _, want := range []string{`aria-label="Settings"`, `href="/settings/network" aria-current>Network</a>`, `href="/machines">Machines</a>`} {
		if !strings.Contains(html, want) {
			t.Errorf("the tab strip lacks %q: %s", want, html)
		}
	}
}

func TestTheTopBarNamesItsLinksAndHoldsTheMenuMachinesJSCloses(t *testing.T) {
	t.Parallel()
	html := htmlOf(t, topBar(page{Person: "Mia", Name: "Mia", SignOut: true}, "tasks"))
	for _, want := range []string{
		`aria-label="Main"`, `href="/tasks" aria-current>Tasks</a>`, `href="/settings">Settings</a>`,
		`<details id="account-menu" class="menu `, `aria-haspopup="menu">M</summary>`, `role="menu"`, `role="menuitem">Sign out</button>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the top bar lacks %q: %s", want, html)
		}
	}
	if n := strings.Count(html, "aria-current"); n != 1 {
		t.Errorf("%d links are current, want 1", n)
	}
}

func TestEachPillToneHasItsOwnColours(t *testing.T) {
	t.Parallel()
	seen := map[string]pillTone{}
	for _, tone := range []pillTone{toneNeutral, toneOK, toneWarn, toneBad, toneInfo} {
		c := pillClass(tone)
		if prev, dup := seen[c]; dup {
			t.Errorf("tones %d and %d share the class %q", prev, tone, c)
		}
		seen[c] = tone
	}
}
