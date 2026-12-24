package web

import (
	"testing"
)

// savedTaskKey is the key of the call proposeOn makes as mia, as the unchanged tool computed it before the settings
// target: an ask kept under it is found again by the same call.
const savedTaskKey = "606333739310f13e"

func TestASavedTaskCallKeepsTheKeyItHadBeforeTheSettingsTarget(t *testing.T) {
	g := proposeRig(namedSaved("project-map", "Project map"))
	if _, isErr := proposeOn(t, g, "project-map"); isErr {
		t.Fatal("refused")
	}
	if got := g.asks.list[0].Key; got != savedTaskKey {
		t.Errorf("the key is %q, want %q", got, savedTaskKey)
	}
}
