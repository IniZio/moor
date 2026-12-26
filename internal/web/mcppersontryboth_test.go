package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// triesBothFake keeps Try 5 over saved task audit, which changes the saved task and the home together.
type triesBothFake struct {
	triesFake
	change domain.TryChange
}

func (f triesBothFake) LoadTry(ctx context.Context, id domain.TryID) (domain.HomeTry, error) {
	t, err := f.triesFake.LoadTry(ctx, id)
	t.Change = f.change
	return t, err
}

func TestTryReadNamesTheSavedTaskAndTheHomeRefATryChangesTogether(t *testing.T) {
	for name, c := range map[string]struct {
		change domain.TryChange
		head   string
	}{
		"a draft and a ref":       {domain.SpecVersions{Text: "name: audit\n", Base: 27, AtHome: domain.HomeRefs{Ref: "cases-json"}}, "draft against v27 · organisation home cases-json against the newest home"},
		"a version and both refs": {domain.SpecVersions{Version: 3, Base: 2, AtHome: domain.HomeRefs{Ref: "cases-json", BaseRef: "main"}}, "v3 against v2 · organisation home cases-json against main"},
		"a saved task alone":      {domain.SpecVersions{Version: 3, Base: 2}, "spec v3 against v2"},
		"the home alone":          {domain.HomeRefs{Ref: "cases-json", BaseRef: "main"}, "home cases-json against main"},
		"the home and the newest": {domain.HomeRefs{Ref: "cases-json"}, "home cases-json against the newest home"},
	} {
		g := newPersonRig()
		g.preload(t, "11", shopWeb, "github.com/mia")
		g.preload(t, "12", docsSite, "github.com/cy")
		srv := g.toolPortal(t, func(_ *Config, d *Deps) {
			d.HomeTries, d.Results, d.Blocked = triesBothFake{change: c.change}, noWords{}, noRefused{}
		})
		text, isErr := asPerson(t, srv, "mia.session", "try_read", map[string]any{"try": 5})
		if want := "try 5 on audit: " + c.head + "\nruns per case and arm: 1\n"; isErr || !strings.Contains(text, want) {
			t.Errorf("%s: error %v, want %q in %q", name, isErr, want, text)
		}
	}
}

func TestOnlyADraftThatComesWithAHomeRefHasANoteThatTheHomeRefIsNotSaved(t *testing.T) {
	const note = "Saving keeps the saved task only. It does not merge cases-json into the main branch of the organisation home."
	for name, c := range map[string]struct {
		change domain.TryChange
		want   string
	}{
		"a draft and a ref":   {domain.SpecVersions{Text: "name: audit\n", Base: 2, AtHome: domain.HomeRefs{Ref: "cases-json"}}, note},
		"a version and a ref": {domain.SpecVersions{Version: 3, Base: 2, AtHome: domain.HomeRefs{Ref: "cases-json"}}, ""},
		"a draft alone":       {domain.SpecVersions{Text: "name: audit\n", Base: 2}, ""},
		"a ref alone":         {domain.HomeRefs{Ref: "cases-json"}, ""},
	} {
		if got := homeNote(c.change, ""); got != c.want {
			t.Errorf("%s: the note is %q, want %q", name, got, c.want)
		}
	}
}

func TestTheNoteNamesTheHomeRepositoryWhenThePageKnowsIt(t *testing.T) {
	c := domain.SpecVersions{Text: "name: audit\n", Base: 2, AtHome: domain.HomeRefs{Ref: "cases-json"}}
	const want = "Saving keeps the saved task only. It does not merge cases-json into the main branch of oursky/os-agent."
	if got := homeNote(c, "oursky/os-agent"); got != want {
		t.Errorf("the note is %q, want %q", got, want)
	}
}
