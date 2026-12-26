package web

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// savedText is what a person's agent reads back: long past a task row's cut, with a missing last newline, tabs, trailing
// spaces, a blank line and a fence, none of which a read may change.
var savedText = "name: Project map\nprompt: |\n  Map the project.\t\n\n  ```yaml  \n  key: value\n" + strings.Repeat("  # a long line of the stored prompt, kept whole\n", 80) + "harness: claude"

func savedReadRig(t *testing.T) *personRig {
	t.Helper()
	g := proposeRig(namedSaved("project-map", "Project map"), namedSaved("notes", "Notes"))
	saved, err := g.specs.Save(context.Background(), domain.TaskSpecSave{File: domain.SavedSpecDir + "project-map.yaml", SettingsSave: domain.SettingsSave{Base: 1, Text: savedText, By: miaPerson}})
	if err != nil || saved.Version.N != 2 {
		t.Fatalf("save v2: %v, %+v", err, saved)
	}
	return g
}

func TestSavedTaskReadGivesTheNewestVersionAndTheStoredTextByteForByte(t *testing.T) {
	srv := savedReadRig(t).portal(t)
	for _, task := range []string{"project-map", "Project map", " project map "} {
		text, isErr := asPerson(t, srv, "mia.session", "saved_task_read", map[string]any{"task": task})
		if want := "saved task project-map v2:\n" + savedText; isErr || text != want {
			t.Errorf("%q: error %v, text of %d bytes differs from the %d stored", task, isErr, len(text), len(want))
		}
	}
}

func TestSavedTaskReadGivesAnOlderVersionWhenAskedAndRefusesOneThatWasNeverSaved(t *testing.T) {
	srv := savedReadRig(t).portal(t)
	if text, isErr := asPerson(t, srv, "mia.session", "saved_task_read", map[string]any{"task": "project-map", "version": 1}); isErr || text != "saved task project-map v1:\nname: Project map\n" {
		t.Errorf("v1: error %v, %q", isErr, text)
	}
	for _, version := range []int{3, -1} {
		text, isErr := asPerson(t, srv, "mia.session", "saved_task_read", map[string]any{"task": "project-map", "version": version})
		if want := "saved task project-map has no version " + strconv.Itoa(version) + ". Its newest is v2.\n"; !isErr || text != want {
			t.Errorf("v%d: error %v, %q, want %q", version, isErr, text, want)
		}
	}
}

func TestSavedTaskReadRefusesAnUnknownNameWithTheNamesThatExist(t *testing.T) {
	srv := savedReadRig(t).portal(t)
	text, isErr := asPerson(t, srv, "mia.session", "saved_task_read", map[string]any{"task": "Nothing here"})
	if want := "no saved task is named \"Nothing here\". Saved tasks: Project map, Notes.\n"; !isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
}

func TestSavedTaskReadIsOfferedToWhoeverMayListSavedTasks(t *testing.T) {
	g := savedReadRig(t)
	srv := g.portal(t)
	for _, token := range []string{"mia.session", "ben.session", "cy.session"} {
		list, _ := asPerson(t, srv, token, "saved_task_list", nil)
		text, isErr := asPerson(t, srv, token, "saved_task_read", map[string]any{"task": "notes"})
		if isErr || text != "saved task notes v1:\nname: Notes\n" || !strings.Contains(list, "Notes\n") {
			t.Errorf("%s: error %v, %q", token, isErr, text)
		}
	}
	cs, err := desk(t, srv, "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	task, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range toolsOf(t, task) {
		if name == "saved_task_read" {
			t.Error("a task's desk is offered saved_task_read")
		}
	}
}

func TestProposeSaysToReadTheSavedTaskTextFirst(t *testing.T) {
	list, err := agent(t, proposeRig().portal(t), "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "propose" {
			if !strings.Contains(tool.Description, "saved_task_read") {
				t.Errorf("propose says %q", tool.Description)
			}
			return
		}
	}
	t.Error("no propose tool")
}
