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
		`aria-label="Settings"`, `href="/settings/network" aria-current="page"><span class="os-sidebar-text">Network</span>`, `href="/repositories"><span class="os-sidebar-text">Repositories</span>`,
		`href="/machines"><span class="os-sidebar-text">Machines</span>`, `href="/settings/connections"><span class="os-sidebar-text">Connections</span>`, `href="/settings/yaml"><span class="os-sidebar-text">As YAML</span>`,
		"Organisation settings · v3", `<span id="setnote-history" class="os-sidebar-count">3</span></a>`,
		`<span id="setnote-machines" class="os-sidebar-count">3 online</span>`,
		`<span id="setnote-connections" class="os-sidebar-count"><span class="mo-st-warn">1 missing</span></span>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the section list lacks %q: %s", want, html)
		}
	}
	if fresh := htmlOf(t, settingsFrame(page{}, "general")); strings.Contains(fresh, "· v0") || strings.Contains(fresh, "setnote-history") {
		t.Errorf("an organisation that never saved names a version: %s", fresh)
	}
}

func TestAPhoneOpensSettingsAtTheListOfSectionsAndGoesBackToItFromEach(t *testing.T) {
	t.Parallel()
	notes := map[string]sectionNote{"keys": {Text: "1 missing", Warn: true}}
	index := htmlOf(t, settingsIndex(page{Own: true, Settings: 2, Notes: notes}))
	for _, want := range []string{
		`<h1 class="os-breadcrumb-current" aria-current="page">Settings</h1>`, `class="mo-set-index" aria-label="Settings"`, "Organisation settings · v2",
		`href="/settings/keys"><span>Your keys</span>`, `<span class="mo-st-warn">1 missing</span>`, `data-glyph="chevron-right"`,
		`href="/settings/sections" aria-current="page"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("the list page lacks %q: %s", want, index)
		}
	}
	if strings.Contains(index, `<a href="/settings/keys" aria-current`) || strings.Contains(index, "os-breadcrumb-link") {
		t.Errorf("the list page marks a section or shows a trail: %s", index)
	}
	section := htmlOf(t, layout(page{}, "settings", settingsBar("network", nil, nil)))
	if !strings.Contains(section, `<a class="os-icon-button mo-phone-only" data-size="md" href="/settings/sections" aria-label="Settings">`) {
		t.Errorf("a section's head has no way back to the list: %s", section)
	}
	if !strings.Contains(section, `href="/settings" aria-current="page" aria-describedby="rail-tip-settings"`) {
		t.Errorf("a wide screen's Settings no longer opens General: %s", section)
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
