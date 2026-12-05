package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const seedNote = "repos/github.com/example-org/shop-web/seed-data/SKILL.md"

func proposeReq(id, token, key string) req {
	body, _ := json.Marshal(map[string]any{
		"key": key, "kind": "propose", "text": "Run the dependency check at seven\n\nThe six o'clock run overlaps the backup.",
		"files": []map[string]string{{"path": depFile, "text": depNewer}, {"path": seedNote, "text": "- Teacher login t1. <!-- from: task/" + id + ", kind: repo -->\n"}},
	})
	return req{method: http.MethodPost, path: "/internal/tasks/" + id + "/asks", json: true, body: string(body), headers: map[string]string{"Authorization": "Bearer " + token}}
}

func TestAProposalOpensAHomeChangeAsTheAppOnceAndTheTaskKeepsRunning(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	id := runningPlain(t, r.app, "")
	var got jsonAskFull
	reply := r.app.do(proposeReq(id, r.app.taskToken(id), "p1"))
	reply.has(t, http.StatusOK, `"kind":"propose"`)
	if err := json.Unmarshal([]byte(reply.body), &got); err != nil || got.Change == "" || got.Branch != "moor/task-"+id+"-p1" {
		t.Fatalf("the proposal %s (%v), want its branch and page", reply.body, err)
	}
	r.app.do(proposeReq(id, r.app.taskToken(id), "p1")).has(t, http.StatusOK, `"change":"`+got.Change+`"`)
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
	r.app.do(proposeReq(id, r.app.taskToken(id), "p1")).has(t, http.StatusOK, `"superseded":false`)
	r.as(homeWriter).call(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(got.ID, 10) + "/answer", json: true, body: `{"answer":"merge"}`}).
		has(t, http.StatusConflict, "merged or dropped on its page")
}

func TestAProposalNeedsCleanHomePathsAndTheTasksOwnToken(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	id := runningPlain(t, r.app, "")
	r.app.do(proposeReq(id, r.app.taskToken("other"), "p1")).has(t, http.StatusUnauthorized)
	bad := proposeReq(id, r.app.taskToken(id), "p2")
	bad.body = `{"key":"p2","kind":"propose","text":"x","files":[{"path":"../etc/passwd","text":"x"}]}`
	r.app.do(bad).has(t, http.StatusBadRequest)
	if n := len(r.gh.Opened()); n != 0 {
		t.Fatalf("%d pull requests opened", n)
	}
}

type jsonAskFull struct {
	ID     int64  `json:"id"`
	Branch string `json:"branch"`
	Change string `json:"change"`
}

func TestAProposalFromATaskATryStartedIsRefusedAndOpensNothing(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	r.app.seed(measured("43"))
	r.app.do(proposeReq("43", r.app.taskToken("43"), "p1")).has(t, http.StatusConflict, "measured by a Try")
	if n := len(r.gh.Opened()); n != 0 {
		t.Fatalf("%d pull requests opened", n)
	}
}

func TestAProposedTeamNotesLineOpensAHomeChangeOfTheRepositorysNotesFile(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	id := runningPlain(t, r.app, "")
	const notes = "repos/github.com/example-org/shop-web/AGENTS.md"
	line := "- Subjects read [WP-n] area: what. <!-- from: task/" + id + ", kind: repo -->\n"
	body, _ := json.Marshal(map[string]any{
		"key": "n1", "kind": "propose", "text": "Note the subject style\n\nThe repository writes it nowhere.",
		"files": []map[string]string{{"path": notes, "text": line}},
	})
	var got jsonAskFull
	reply := r.app.do(req{method: http.MethodPost, path: "/internal/tasks/" + id + "/asks", json: true, body: string(body), headers: map[string]string{"Authorization": "Bearer " + r.app.taskToken(id)}})
	reply.has(t, http.StatusOK, `"kind":"propose"`)
	if err := json.Unmarshal([]byte(reply.body), &got); err != nil || got.Change == "" {
		t.Fatalf("the proposal %s (%v), want its page", reply.body, err)
	}
	if opened := r.gh.Opened(); len(opened) != 1 || opened[0].Title != "Note the subject style" {
		t.Fatalf("pull requests %+v, want the notes change", opened)
	}
	if text, _ := r.gh.BranchFile(homePath, got.Branch, notes); text != line {
		t.Errorf("the branch's notes hold %q, want %q", text, line)
	}
}
