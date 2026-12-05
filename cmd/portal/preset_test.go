package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func presetApp(t *testing.T, doc string) (*app, tokens) {
	t.Helper()
	a := newApp(t)
	a.do(put("Mia", 0, doc)).has(t, http.StatusOK)
	a.seed(seeded("41", 1, domain.Running, "Mia"))
	return a, newTokens(a.key)
}

func TestATaskWithNoRulesGetsThePresetOnItsBoxProxyOnly(t *testing.T) {
	t.Parallel()
	a, tk := presetApp(t, "repositories: []\n")
	box := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	box.has(t, http.StatusOK, `"preset-npm"`, `"registry.npmjs.org"`, `["*"]`, `"deb.debian.org:80"`)
	a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.DeskProxy), "")).lacks(t, "registry.npmjs.org")
}

func TestTheOffSwitchAndAGroupListReachTheProxy(t *testing.T) {
	t.Parallel()
	off, tk := presetApp(t, "repositories: []\npreset_hosts: []\n")
	off.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), "")).lacks(t, "registry.npmjs.org", "preset-")
	some, tk := presetApp(t, "repositories: []\npreset_hosts: [pypi]\n")
	got := some.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	got.has(t, http.StatusOK, `"pypi.org"`)
	got.lacks(t, "registry.npmjs.org")
}

func TestAWrongPresetGroupIsRefusedOnSaveWithItsLine(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, "repositories: []\npreset_hosts:\n  - npm\n  - npmjs\n")).has(t, http.StatusUnprocessableEntity, `"line":4`, "preset host group")
}
