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

func TestTheSettingsListMarksOnlyTheCurrentSectionAndNamesTheVersion(t *testing.T) {
	t.Parallel()
	notes := map[string]sectionNote{"machines": {Text: "3 online"}, "connections": {Text: "1 missing", Warn: true}}
	html := htmlOf(t, settingsFrame(page{Settings: 3, Notes: notes}, "network"))
	if n := strings.Count(html, "aria-current"); n != 1 {
		t.Errorf("%d sections are current, want 1: %s", n, html)
	}
	for _, want := range []string{
		`aria-label="Settings"`, `href="/settings/network" aria-current="page"><span>Network</span>`, `href="/repositories"><span>Repositories</span>`,
		`href="/machines"><span>Machines</span>`, `href="/settings/connections"><span>Connections</span>`, `href="/settings/yaml"><span>As YAML</span>`,
		"Organisation settings · v3", `<span id="setnote-history" class="mo-set-note">3</span></a>`,
		`<span id="setnote-machines" class="mo-set-note">3 online</span>`,
		`<span id="setnote-connections" class="mo-set-note"><span class="mo-st-warn">1 missing</span></span>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the section list lacks %q: %s", want, html)
		}
	}
	if fresh := htmlOf(t, settingsFrame(page{}, "general")); strings.Contains(fresh, "· v0") || strings.Contains(fresh, "setnote-history") {
		t.Errorf("an organisation that never saved names a version: %s", fresh)
	}
}

func TestTheRailNamesItsLinksAndHoldsTheAccountMenu(t *testing.T) {
	t.Parallel()
	html := htmlOf(t, rail(page{Person: "Mia", Name: "Mia", SignOut: true}, "tasks"))
	for _, want := range []string{
		`aria-label="moor"`, `href="/tasks" aria-current="page"`, `<span class="os-sidebar-text">Tasks</span>`, `href="/settings" aria-describedby="rail-tip-settings"`,
		`popovertarget="account-menu" aria-haspopup="menu"`, `>M</span>`, `id="account-menu" class="os-menu-popup" popover role="menu"`, `<span class="os-menu-label">Sign out</span></button>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the rail lacks %q: %s", want, html)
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
