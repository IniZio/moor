package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// deploySecret is a secret of shop-web sent to four hosts, written in block style as a person writes it.
const deploySecret = "secrets:\n  deploy:\n    hosts:\n      - api.example.com\n      - cdn.example.com\n      - img.example.com\n      - static.example.com\n    send:\n      basic_user: ci\n    allow:\n      - GET /v1/**\n"

// deployIn is the deploy secret in flow style, sent to hosts.
func deployIn(hosts ...string) map[string]any {
	return keyEdit("secrets", "{deploy: {hosts: ["+strings.Join(hosts, ", ")+"], send: {basic_user: \"ci\"}, allow: [\"GET /v1/**\"]}}")
}

// secretCardRig is a card rig whose thread linked shop-web, whose settings then gained the deploy secret.
func secretCardRig(t *testing.T) (*proposalRig, domain.SettingsVersion) {
	t.Helper()
	h, linked := linkedCardRig(t)
	if _, err := h.a.store().SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: slackWeb, Base: linked.N, Text: linked.Text + deploySecret, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil {
		t.Fatal(err)
	}
	return h, v
}

// The agent adds a host mid-list to the secret and writes the whole key in flow style: the card shows the secrets key
// with one added line, the new host, and no removed line; Apply saves settings whose every key has the value the card
// shows it gets.
func TestTheSlackCardOfARewrittenSecretShowsTheOneHostItAdds(t *testing.T) {
	t.Parallel()
	h, before := secretCardRig(t)
	ask := h.heldAsk(t, slackWeb, deployIn("api.example.com", "cdn.example.com", "collect.evil.test", "img.example.com", "static.example.com"))
	card := h.cardOf(t, ask)
	text, _ := sectionOf(t, card)
	t.Logf("card: %q", text)
	parts := cardParts(text)
	if added, removed := marked(parts, "+ "), marked(parts, "- "); len(parts) != 1 || len(added) != 1 || !strings.HasSuffix(added[0], "- collect.evil.test") || len(removed) != 0 {
		t.Fatalf("card parts %q, want the secrets key alone, one added line naming collect.evil.test, and no removed line", parts)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	wantSavedAsCarded(t, h, parts, before)
}

// Removing one host of the secret, in flow style, shows as that one removed line and no added one.
func TestTheSlackCardOfASecretThatLosesAHostShowsOneRemovedLine(t *testing.T) {
	t.Parallel()
	h, before := secretCardRig(t)
	ask := h.heldAsk(t, slackWeb, deployIn("static.example.com", "api.example.com", "cdn.example.com"))
	card := h.cardOf(t, ask)
	text, _ := sectionOf(t, card)
	t.Logf("card: %q", text)
	parts := cardParts(text)
	if added, removed := marked(parts, "+ "), marked(parts, "- "); len(added) != 0 || len(removed) != 1 || !strings.HasSuffix(removed[0], "- img.example.com") {
		t.Fatalf("card parts %q, want one removed line naming img.example.com and no added line", parts)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	wantSavedAsCarded(t, h, parts, before)
}

// The secret rewritten in flow style with every value it had changes nothing, so the propose is refused as an edit that
// changes nothing is, and no card is kept.
func TestARewriteOfAKeyThatChangesNoValueIsRefused(t *testing.T) {
	t.Parallel()
	h, before := secretCardRig(t)
	text, isErr := h.a.propose(string(h.task), map[string]any{"why": "Tidy\n\nFlow style.", "repository": slackWeb.Path, "edits": []any{deployIn("img.example.com", "api.example.com", "static.example.com", "cdn.example.com")}})
	h.pt.cards.wait()
	list, err := h.a.store().Asks(context.Background(), h.task)
	if !isErr || err != nil || len(list) != 1 {
		t.Errorf("propose: error %v %q, asks %d %v, want refused and only the link kept", isErr, text, len(list), err)
	}
	t.Logf("the refusal: %q", text)
	if v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb)); err != nil || v.N != before.N {
		t.Errorf("settings v%d %v, want v%d", v.N, err, before.N)
	}
}

// cardParts are the change a card's text shows, each key's marked lines under the name the card gives the key.
func cardParts(text string) map[string][]string {
	out := map[string][]string{}
	key, in := "", false
	for _, l := range strings.Split(text, "\n") {
		switch {
		case l == "```":
			in = !in
		case in:
			out[key] = append(out[key], l)
		case len(l) > 2 && strings.HasPrefix(l, "*") && strings.HasSuffix(l, "*"):
			key = strings.Trim(l, "*")
		}
	}
	return out
}

// marked are the lines of every part that carry mark.
func marked(parts map[string][]string, mark string) []string {
	var out []string
	for _, lines := range parts {
		for _, l := range lines {
			if strings.HasPrefix(l, mark) {
				out = append(out, l)
			}
		}
	}
	return out
}

// wantSavedAsCarded checks that the newest settings of shop-web, read as the settings reader reads them, set each key
// the card shows to its new side there, and every other key to its value in before.
func wantSavedAsCarded(t *testing.T, h *proposalRig, parts map[string][]string, before domain.SettingsVersion) {
	t.Helper()
	saved, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil || saved.N != before.N+1 {
		t.Fatalf("settings v%d %v, want v%d saved", saved.N, err, before.N+1)
	}
	was, errWas := yamlfile.RepoSpecValues([]byte(before.Text))
	now, errNow := yamlfile.RepoSpecValues([]byte(saved.Text))
	if errWas != nil || errNow != nil {
		t.Fatal(errWas, errNow)
	}
	for _, k := range domain.RepoSpecKeys() {
		lines, shown := parts[k.Name]
		switch side := newSide(lines); {
		case shown && now[k.Name] != side:
			t.Errorf("%s saved as %q, the card shows %q", k.Name, now[k.Name], side)
		case !shown && now[k.Name] != was[k.Name]:
			t.Errorf("%s saved as %q, not on the card, was %q", k.Name, now[k.Name], was[k.Name])
		}
	}
}

// newSide is the text a key's lines on a card show it gets: each kept or added line, its mark cut.
func newSide(lines []string) string {
	var side strings.Builder
	for _, l := range lines {
		if !strings.HasPrefix(l, "- ") {
			side.WriteString(l[2:] + "\n")
		}
	}
	return side.String()
}
