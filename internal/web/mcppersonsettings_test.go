package web

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

const (
	miaPerson domain.Person = "github.com/mia"
	anaPerson domain.Person = "github.com/ana"
)

// knownNotify is the portal's Notify with nobody watching and the known people, who an @ in a note can name.
type knownNotify struct {
	Notify
	known []domain.Person
}

func (knownNotify) Watches(context.Context) (map[domain.Person]domain.Watches, error) {
	return nil, nil
}
func (k knownNotify) KnownPeople(context.Context) ([]domain.Person, error) { return k.known, nil }
func (knownNotify) PushPeople(context.Context, domain.Repo) ([]domain.Person, error) {
	return nil, nil
}

// orgSettings is the organisation settings at one version, saved by savers.
type orgSettings struct {
	SettingsService
	newest domain.SettingsVersion
	savers []domain.Person
}

func (o orgSettings) Current(context.Context) (domain.SettingsVersion, error) { return o.newest, nil }

func (o orgSettings) History(context.Context) ([]domain.SettingsEntry, error) {
	var out []domain.SettingsEntry
	for _, p := range o.savers {
		out = append(out, domain.SettingsEntry{SettingsVersion: domain.SettingsVersion{SavedBy: p}})
	}
	return out, nil
}

const settingsV33 = "rules:\n  shop:\n    hosts: [shop.example.com]\n"

// settingsRig is the person rig with the organisation settings at v33, which savers saved, and the saved task project-map,
// which mia saved.
func settingsRig(savers ...domain.Person) *personRig {
	g := proposeRig(namedSaved("project-map", "Project map"))
	g.org = orgSettings{newest: domain.SettingsVersion{N: 33, Text: settingsV33}, savers: savers}
	return g
}

// unsavedRig is settingsRig with the saved task saved by nobody, and known as the people an @ in a note can name.
func unsavedRig(known ...domain.Person) *personRig {
	g := newPersonRig()
	g.specs = taskspec.New(newTable(), forgeParser{}, fixedClock{})
	g.source = homeSpecs{[]domain.SpecFile{namedSaved("project-map", "Project map")}}
	g.notify = knownNotify{known: known}
	g.org = orgSettings{newest: domain.SettingsVersion{N: 33, Text: settingsV33}}
	return g
}

// endedBefore keeps no proposal but answers the one of ask 41 that ended as answer.
type endedBefore struct {
	*questions
	answer string
}

func (e endedBefore) ProposeTaskless(_ context.Context, in domain.Ask) (domain.Ask, error) {
	in.ID, in.Answered, in.Answer, in.Spec.Base = 41, true, e.answer, 33
	return in, nil
}

func filesEdit() []map[string]any {
	return []map[string]any{{"key": "rules.shop.graphql_mutations", "value": "[]"}}
}

func settingsCall(g *personRig, t *testing.T, args map[string]any) (string, bool) {
	t.Helper()
	return asPerson(t, g.portalAtItsDeadline(t), "mia.session", "propose", args)
}

func TestProposeReadsTheSettingsWhenGivenTheTargetAndNoChange(t *testing.T) {
	g := settingsRig(miaPerson)
	want := "the organisation settings v33 follow. To change them, call propose again with target settings, note and edits, each a key and its whole new value as YAML, " +
		"such as edits: [{\"key\": \"rules.example.hosts\", \"value\": \"[api.example.com]\"}]. Give text only to rewrite the whole document.\n" +
		"```yaml\n" + settingsV33 + "```\n"
	if text, isErr := settingsCall(g, t, map[string]any{"target": "settings"}); isErr || text != want {
		t.Errorf("error %v, got\n%s\nwant\n%s", isErr, text, want)
	}
	if got := len(g.asks.list); got != 0 {
		t.Errorf("a read kept %d asks", got)
	}
	text, isErr := asPerson(t, g.portal(t), domain.ServiceTokenPrefix+"agent", "propose", map[string]any{"target": "settings"})
	if isErr || text != want {
		t.Errorf("a service token reads too: error %v, %q", isErr, text)
	}
}

// wrongCall is a call the tool refuses with refusal, over settings that savers saved.
type wrongCall struct {
	name    string
	args    map[string]any
	savers  []domain.Person
	refusal string
}

// settingsArgs is a proposal of edits of the settings, with each of more set, or left out for a nil one.
func settingsArgs(more map[string]any) map[string]any {
	args := map[string]any{"target": "settings", "note": "n", "edits": filesEdit()}
	for k, v := range more {
		args[k] = v
		if v == nil {
			delete(args, k)
		}
	}
	return args
}

func wrong(name string, args map[string]any, savers []domain.Person, refusal string) wrongCall {
	return wrongCall{name, args, savers, refusal}
}

func TestProposeRefusesEachWrongCallInTheWordsAnAgentReads(t *testing.T) {
	big := strings.Repeat("x", maxProposal)
	mia, nightly := []domain.Person{miaPerson}, []domain.Person{domain.ServicePerson("nightly")}
	edits := settingsArgs
	for _, c := range []wrongCall{
		wrong("a task with the settings", edits(map[string]any{"task": "project-map"}), mia, "give task or target settings, not both\n"),
		wrong("edits and text", edits(map[string]any{"text": settingsV33}), mia, "give edits or text, not both: edits change some keys, text is the whole document\n"),
		wrong("no note", edits(map[string]any{"note": ""}), mia, "a proposal needs its note: the title line, then the reason\n"),
		wrong("over 1 MiB", edits(map[string]any{"edits": nil, "text": big}), mia, "a proposal holds at most 1 MiB, and this one holds more\n"),
		wrong("a target that is none", edits(map[string]any{"target": "home"}), mia, "give target task_spec, for a saved task, or settings, for the organisation settings, not \"home\"\n"),
		wrong("a saved task with no task", edits(map[string]any{"target": "task_spec"}), mia, "give task, the saved task to change, with target task_spec\n"),
		wrong("no task and no target", edits(map[string]any{"target": nil}), mia, "give task, the saved task to change, with target task_spec\n"),
		wrong("nobody saved the settings", edits(nil), nil, "nobody can decide this yet, name a person who decides in note with an @ before their login\n"),
		wrong("only a service saved them", edits(nil), nightly, "nobody can decide this yet, name a person who decides in note with an @ before their login\n"),
	} {
		g := settingsRig(c.savers...)
		if text, isErr := settingsCall(g, t, c.args); !isErr || text != c.refusal {
			t.Errorf("%s: error %v, got %q, want %q", c.name, isErr, text, c.refusal)
		}
		if got := len(g.asks.list); got != 0 {
			t.Errorf("%s: a refused call kept %d asks", c.name, got)
		}
	}
}

func TestProposeRefusesASavedTaskNobodyHasSavedAsItDoesTheSettings(t *testing.T) {
	g := unsavedRig()
	args := map[string]any{"task": "project-map", "note": "n", "edits": filesEdit()}
	want := "nobody can decide this yet, name a person who decides in note with an @ before their login\n"
	if text, isErr := settingsCall(g, t, args); !isErr || text != want {
		t.Errorf("error %v, got %q, want %q", isErr, text, want)
	}
	if got := len(g.asks.list); got != 0 {
		t.Errorf("a refused call kept %d asks", got)
	}
}

func TestProposeProposesEditsOfTheSettingsAndAnswersWithTheVersionAndTheAddress(t *testing.T) {
	g := settingsRig(miaPerson)
	text, isErr := settingsCall(g, t, map[string]any{"target": "settings", "note": "Ask for graphql\nThe probe needs it", "edits": filesEdit()})
	want := "Proposed a change to the organisation settings over v2. A person applies or drops it at /inbox?item=ask-1\n"
	if isErr || text != want {
		t.Fatalf("error %v, %q, want %q", isErr, text, want)
	}
	got := g.asks.list
	if len(got) != 1 || got[0].Spec.File != domain.SettingsDoc || got[0].Kind != domain.AskPropose || got[0].From != miaPerson || got[0].Text != "Ask for graphql\nThe probe needs it" ||
		len(got[0].SpecEdits) != 1 || got[0].SpecEdits[0] != (domain.SpecEdit{Key: "rules.shop.graphql_mutations", Value: "[]"}) || got[0].Task != "" {
		t.Errorf("kept %+v", got)
	}
}

func TestProposeProposesTheWholeTextOfTheSettings(t *testing.T) {
	g := settingsRig(miaPerson)
	whole := settingsV33 + "protected_branches: [main]\n"
	text, isErr := settingsCall(g, t, map[string]any{"target": "settings", "note": "Protect main", "text": whole})
	if isErr || !strings.HasPrefix(text, "Proposed a change to the organisation settings over v2.") {
		t.Fatalf("error %v, %q", isErr, text)
	}
	if got := g.asks.list; len(got) != 1 || got[0].Spec.File != domain.SettingsDoc || got[0].Spec.Text != whole || len(got[0].SpecEdits) != 0 {
		t.Errorf("kept %+v", got)
	}
}

func TestTheSameCallKeepsOneKeyAndTheTargetOfASavedTaskIsOneWhetherNamedOrLeftOut(t *testing.T) {
	g := settingsRig(miaPerson)
	saved := map[string]any{"task": "project-map", "note": "Say more", "edits": []map[string]any{{"key": "prompt", "value": "Read the map."}}}
	named := map[string]any{"target": "task_spec", "task": "project-map", "note": "Say more", "edits": []map[string]any{{"key": "prompt", "value": "Read the map."}}}
	settings := map[string]any{"target": "settings", "note": "Say more", "edits": []map[string]any{{"key": "prompt", "value": "Read the map."}}}
	for _, args := range []map[string]any{saved, saved, named, settings, settings} {
		if _, isErr := settingsCall(g, t, args); isErr {
			t.Fatalf("%v refused", args)
		}
	}
	k := func(i int) string { return g.asks.list[i].Key }
	if k(0) != k(1) || k(0) != k(2) {
		t.Errorf("a saved task call keys %q, again %q, naming task_spec %q, want one key", k(0), k(1), k(2))
	}
	if k(3) != k(4) || k(3) == k(0) {
		t.Errorf("a settings call keys %q and again %q, saved task %q, want one key, not the saved task's", k(3), k(4), k(0))
	}
}

func TestProposeEndedBeforeIsAnsweredWithItsNumberAndHowItEnded(t *testing.T) {
	for _, target := range []string{"settings", "task_spec"} {
		for _, ended := range []string{domain.DropAnswer, domain.ApplyAnswer, domain.StaleAnswer} {
			g := settingsRig(miaPerson)
			g.proposer = endedBefore{questions: g.asks, answer: ended}
			args := map[string]any{"target": target, "note": "n", "edits": filesEdit()}
			if target == "task_spec" {
				args["task"] = "project-map"
			}
			want := fmt.Sprintf("This change was proposed before as ask 41, which ended as %s.\n", ended)
			if text, isErr := settingsCall(g, t, args); isErr || text != want {
				t.Errorf("%s ended as %s: error %v, %q, want %q", target, ended, isErr, text, want)
			}
		}
	}
}

func TestANoteThatNamesAPersonWhoDecidesIsKeptWithNobodyWhoSavedAndOneThatNamesAServiceIsNot(t *testing.T) {
	for _, target := range []string{"settings", "task_spec"} {
		for name, c := range map[string]struct {
			note string
			want string
		}{
			"a person who decides": {"Allow files\nAsk @github.com/ana", "Proposed a change to "},
			"a service":            {"Allow files\nAsk @service:nightly", "nobody can decide this yet, no @ login in note matches a person who decides, name a person who decides in note with an @ before their login"},
		} {
			g := unsavedRig(anaPerson, domain.ServicePerson("nightly"))
			args := map[string]any{"target": target, "note": c.note, "edits": filesEdit()}
			if target == "task_spec" {
				args["task"] = "project-map"
			}
			if text, _ := settingsCall(g, t, args); !strings.HasPrefix(text, c.want) {
				t.Errorf("%s, %s: %q, want it to start %q", target, name, text, c.want)
			}
		}
	}
}
