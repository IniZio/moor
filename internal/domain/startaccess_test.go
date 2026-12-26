package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func startedOn(spec *domain.Spec, by domain.Person, notes ...string) (domain.Task, []domain.EventRow) {
	repo := domain.Repo{Host: "github.com", Path: "acme/app"}
	t := domain.Task{Repo: repo, Spec: spec, StartedBy: by, Repos: []domain.TaskRepo{{Repo: repo, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgeRead}}}}
	var rows []domain.EventRow
	for i, n := range notes {
		data, _ := json.Marshal(domain.NoteData{Text: n})
		rows = append(rows, domain.EventRow{Seq: int64(i + 1), Kind: domain.KindNote, Data: data})
	}
	return t, rows
}

func TestStartAccessSaysWhoDecidedFromWhatIsStored(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "acme/app"}
	for name, c := range map[string]struct {
		spec    *domain.Spec
		by      domain.Person
		notes   []string
		source  domain.AccessSource
		version int
	}{
		"the repository's settings":     {nil, "github.com/ann", []string{domain.StartNote(domain.SettingsAccess(repo, []domain.ForgeGrant{{Here: true}}, 7))}, domain.AccessSettings, 7},
		"none set there":                {nil, "github.com/ann", []string{domain.StartNote(domain.SettingsAccess(repo, nil, 0))}, domain.AccessDefault, 0},
		"a note about something else":   {nil, "github.com/ann", []string{"review sent"}, domain.AccessPicked, 0},
		"a saved task":                  {&domain.Spec{}, "github.com/ann", nil, domain.AccessSavedTask, 0},
		"an event":                      {nil, domain.EventPerson("github"), nil, domain.AccessUnknown, 0},
		"a retry":                       {nil, "github.com/ann", []string{"retry of 12"}, domain.AccessUnknown, 0},
		"settings, then an applied ask": {nil, "github.com/ann", []string{domain.StartNote(domain.SettingsAccess(repo, []domain.ForgeGrant{{Here: true}}, 7)), domain.SpecAppliedNote("tasks/own-41.yaml", 2, "github.com/ann")}, domain.AccessSettings, 7},
	} {
		task, rows := startedOn(c.spec, c.by, c.notes...)
		got := domain.StartAccessOf(task, rows)
		if got.Source != c.source || got.Version != c.version {
			t.Errorf("%s: source %q version %d, want %q %d", name, got.Source, got.Version, c.source, c.version)
		}
		if got.Changed != strings.Contains(name, "applied") {
			t.Errorf("%s: changed %v", name, got.Changed)
		}
		if len(got.Actions) != 2 || got.Actions[0] != domain.ForgeRead || got.Actions[1] != domain.ForgePush {
			t.Errorf("%s: actions %v, want read, push in the order they are told", name, got.Actions)
		}
	}
}
