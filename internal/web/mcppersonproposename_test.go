package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// ProposeSavedTask keeps the proposal as a person's agent made it, so a test reads which file it is over.
func (q *questions) ProposeSavedTask(_ context.Context, in domain.Ask) (domain.Ask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	in.ID = int64(len(q.list) + 1)
	in.Spec.Base = 2
	q.list = append(q.list, in)
	return in, nil
}

func namedSaved(slug, name string) domain.SpecFile {
	return domain.SpecFile{File: domain.SavedSpecDir + slug + ".yaml", Spec: domain.TaskSpec{Name: domain.SpecName(name)}, Version: 2}
}

func proposeRig(files ...domain.SpecFile) *personRig {
	g := newPersonRig()
	g.specs = taskspec.New(newTable(), forgeParser{}, fixedClock{})
	g.source = homeSpecs{files}
	g.notify = knownNotify{}
	for _, f := range files {
		if _, err := g.specs.Save(context.Background(), domain.TaskSpecSave{File: f.File, SettingsSave: domain.SettingsSave{Text: "name: " + string(f.Spec.Name) + "\n", By: miaPerson}}); err != nil {
			panic(err)
		}
	}
	return g
}

func proposeOn(t *testing.T, g *personRig, task string) (string, bool) {
	t.Helper()
	edits := []map[string]any{{"key": "prompt", "value": "Read the map."}}
	return asPerson(t, g.portal(t), "mia.session", "propose", map[string]any{"task": task, "note": "Say more", "edits": edits})
}

func TestProposeFindsASavedTaskBySlugBeforeName(t *testing.T) {
	g := proposeRig(namedSaved("project-map", "Project map"), namedSaved("other", "project-map"))
	text, isErr := proposeOn(t, g, "project-map")
	if isErr || !strings.HasPrefix(text, "Proposed a change to saved task project-map over v2.") {
		t.Fatalf("error %v, %q", isErr, text)
	}
	if got := g.asks.list; len(got) != 1 || got[0].Spec.File != "tasks/project-map.yaml" {
		t.Errorf("proposed %+v, want one over tasks/project-map.yaml", got)
	}
}

func TestProposeFindsASavedTaskByItsName(t *testing.T) {
	g := proposeRig(namedSaved("project-map", "Project map"), namedSaved("notes", "Notes"))
	text, isErr := proposeOn(t, g, " Project map ")
	if isErr || !strings.HasPrefix(text, "Proposed a change to saved task project-map over v2.") {
		t.Fatalf("error %v, %q", isErr, text)
	}
	if got := g.asks.list; len(got) != 1 || got[0].Spec.File != "tasks/project-map.yaml" {
		t.Errorf("proposed %+v, want one over tasks/project-map.yaml", got)
	}
}

func TestProposeFindsASavedTaskByItsNameInAnotherCase(t *testing.T) {
	g := proposeRig(namedSaved("project-map", "Project map"), namedSaved("notes", "Notes"))
	for _, task := range []string{"project map", "PROJECT MAP", "NOTES"} {
		g.asks.list = nil
		text, isErr := proposeOn(t, g, task)
		if isErr || !strings.HasPrefix(text, "Proposed a change to saved task ") {
			t.Errorf("%q: error %v, %q", task, isErr, text)
		}
		if len(g.asks.list) != 1 {
			t.Errorf("%q: proposed %d", task, len(g.asks.list))
		}
	}
}

func TestProposeRefusesAnotherCaseThatTwoSavedTasksShareAndListsBoth(t *testing.T) {
	g := proposeRig(namedSaved("notes", "Notes"), namedSaved("notes-two", "NOTES"))
	text, isErr := proposeOn(t, g, "nOtes")
	if !isErr || !strings.Contains(text, "Notes") || !strings.Contains(text, "NOTES") || !strings.Contains(text, "more than one") {
		t.Errorf("error %v, %q, want a refusal that lists both names", isErr, text)
	}
	if len(g.asks.list) != 0 {
		t.Errorf("proposed %+v", g.asks.list)
	}
	if text, isErr := proposeOn(t, g, "NOTES"); isErr || !strings.Contains(text, "saved task notes-two") {
		t.Errorf("the exact name: error %v, %q", isErr, text)
	}
}

func TestProposeRefusesAnUnknownSavedTaskAndListsTheSavedNames(t *testing.T) {
	g := proposeRig(namedSaved("project-map", "Project map"), namedSaved("notes", "Notes"))
	for _, task := range []string{"Nothing here", "nothing"} {
		text, isErr := proposeOn(t, g, task)
		if want := "no saved task is named \"" + task + "\". Saved tasks: Project map, Notes.\n"; !isErr || text != want {
			t.Errorf("%q: error %v, %q, want %q", task, isErr, text, want)
		}
	}
	if len(g.asks.list) != 0 {
		t.Errorf("proposed %+v", g.asks.list)
	}
	text, _ := proposeOn(t, proposeRig(), "Nothing")
	if want := "no saved task is named \"Nothing\". The organisation has no saved task yet.\n"; text != want {
		t.Errorf("no saved tasks: %q, want %q", text, want)
	}
}

func TestProposeNamesTheSavedTaskByNameOrSlugInItsArgument(t *testing.T) {
	g := proposeRig()
	tools, err := agent(t, g.portal(t), "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "propose" {
			continue
		}
		schema, _ := tool.InputSchema.(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		task, _ := props["task"].(map[string]any)
		if d, _ := task["description"].(string); !strings.Contains(d, "name") || !strings.Contains(d, "slug") {
			t.Errorf("the task argument says %q, want name and slug", d)
		}
		return
	}
	t.Error("no propose tool")
}
