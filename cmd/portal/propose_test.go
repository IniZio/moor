package main

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const seedNote = "repos/github.com/example-org/shop-web/seed-data/SKILL.md"

const homeWhy = "Run the dependency check at seven\n\nThe six o'clock run overlaps the backup."

// homeArgs are the arguments of a call of the propose tool of task id for two files of the home, the dependency check
// at seven.
func homeArgs(id string) map[string]any {
	files := []map[string]string{{"path": depFile, "text": depNewer}, {"path": seedNote, "text": "- Teacher login t1. <!-- from: task/" + id + ", kind: repo -->\n"}}
	return map[string]any{"why": homeWhy, "target": "home", "files": files}
}

// proposeHome calls the propose tool of task id with homeArgs.
func (a *app) proposeHome(id string) agentCall {
	a.t.Helper()
	return a.callAsTask(id, "propose", homeArgs(id), domain.AskPropose, homeWhy)
}

// proposeFiles calls the propose tool of task id for files of the home.
func (a *app) proposeFiles(id, why string, files []map[string]string) agentCall {
	a.t.Helper()
	return a.callAsTask(id, "propose", map[string]any{"why": why, "target": "home", "files": files}, domain.AskPropose, why)
}

func TestAProposalOpensAHomeChangeAsTheAppOnceAndTheTaskKeepsRunning(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	id := runningPlain(t, r.app, "")
	got := r.app.proposeHome(id).opened(t)
	if got.Change == "" || got.Branch != "moor/task-"+id+"-"+got.Key[:min(len(got.Key), 8)] {
		t.Fatalf("the proposal %+v, want its page and the branch named by its key", got)
	}
	if again := r.app.proposeHome(id).opened(t); again.Change != got.Change {
		t.Errorf("the same call again gave the change %q, want %q", again.Change, got.Change)
	}
	opened := r.gh.Opened()
	if len(opened) != 1 || opened[0].Author != githubtest.AppLogin || opened[0].Title != "Run the dependency check at seven" {
		t.Fatalf("pull requests %+v, want one the App opened", opened)
	}
	if text, _ := r.gh.BranchFile(homePath, got.Branch, depFile); text != depNewer {
		t.Errorf("the branch holds %q", text)
	}
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); text != dependencySpec {
		t.Errorf("main changed to %q", text)
	}
	_, db := r.app.tasks()
	if task, err := db.Load(context.Background(), domain.TaskID(id)); err != nil || task.State != domain.Running {
		t.Fatalf("the task is %s (%v), want it still running", task.State, err)
	}
	r.app.do(supersedeReq(id, r.app.taskToken(id))).has(t, http.StatusOK)
	if again := r.app.proposeHome(id).opened(t); again.Superseded {
		t.Errorf("the proposal %+v is superseded after a relaunch, want it kept", again)
	}
	r.as(homeWriter).call(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(got.ID, 10) + "/answer", json: true, body: `{"answer":"merge"}`}).
		has(t, http.StatusConflict, "merged or dropped on its page")
}

func TestAProposedTeamNotesLineOpensAHomeChangeOfTheRepositorysNotesFile(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	id := runningPlain(t, r.app, "")
	const notes = "repos/github.com/example-org/shop-web/AGENTS.md"
	line := "- Subjects read [WP-n] area: what. <!-- from: task/" + id + ", kind: repo -->\n"
	got := r.app.proposeFiles(id, "Note the subject style\n\nThe repository writes it nowhere.", []map[string]string{{"path": notes, "text": line}}).opened(t)
	if got.Change == "" {
		t.Fatalf("the proposal %+v, want its page", got)
	}
	if opened := r.gh.Opened(); len(opened) != 1 || opened[0].Title != "Note the subject style" {
		t.Fatalf("pull requests %+v, want the notes change", opened)
	}
	if text, _ := r.gh.BranchFile(homePath, got.Branch, notes); text != line {
		t.Errorf("the branch's notes hold %q, want %q", text, line)
	}
}
