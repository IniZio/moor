package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const wikiSpec = "tools:\n  - name: wiki\n    run: openwiki mcp --host claude\n"

// toolEnvOf is the desk variables of the task's session start whose names start with MOOR_TOOL, and whether the
// session started.
func toolEnvOf(m *machineRig, id domain.TaskID) ([]wire.EnvVar, bool) {
	m.sessions.mu.Lock()
	defer m.sessions.mu.Unlock()
	env, ok := m.sessions.deskEnvs[string(id)]
	var out []wire.EnvVar
	for _, v := range env {
		if strings.HasPrefix(v.Name, "MOOR_TOOL") {
			out = append(out, v)
		}
	}
	return out, ok
}

func TestTheDeskGetsTheToolItsOwnRepositoryDeclaresAsTheLineTheBoxRuns(t *testing.T) {
	t.Parallel()
	p, m := setupRig(t, map[domain.Repo]string{shopWeb: wikiSpec}, nil)
	_, db := p.tasks()
	id := p.startReading("Look it up")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	eventually(t, "the session started", func() bool { _, ok := toolEnvOf(m, id); return ok })
	got, _ := toolEnvOf(m, id)
	want := []wire.EnvVar{{Name: domain.ToolEnv, Value: "wiki"}, {Name: domain.ToolRunEnv, Value: "cd '/workspace/shop-web' && openwiki mcp --host claude"}}
	if !slices.Equal(got, want) {
		t.Errorf("desk tool variables %+v, want %+v", got, want)
	}
}

// Another repository's settings never give this task's agent a tool, and a task with no tool starts as before: no
// tool variable and no Box until a command asks for one.
func TestARepositoryThatDeclaresNoToolGivesTheDeskNoneEvenWhenAnotherRepositoryDoes(t *testing.T) {
	t.Parallel()
	p, m := setupRig(t, map[domain.Repo]string{shopDocs: wikiSpec, teamHome: wikiSpec}, nil)
	_, db := p.tasks()
	id := p.startReading("Look it up")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	eventually(t, "the session started", func() bool { _, ok := toolEnvOf(m, id); return ok })
	got, came := toolEnvOf(m, id)
	if !came || len(got) != 0 {
		t.Errorf("desk tool variables %+v (an Up came: %v), want none", got, came)
	}
	if hosts := m.host.boxHosts(); len(hosts) != 0 {
		t.Errorf("the Box was made %d times at start, want none", len(hosts))
	}
}

func toolReq(id, token, body string) req {
	return req{method: http.MethodPost, path: "/internal/tasks/" + id + "/tool-not-started", json: true, body: body, headers: map[string]string{"Authorization": "Bearer " + token}}
}

func TestTheDeskTellingAToolDidNotStartPutsANoteOnTheTask(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	a.do(toolReq(id, "wrong", "{\"name\": \"wiki\", \"error\": \"x\"}")).has(t, http.StatusUnauthorized)
	a.do(toolReq(id, a.taskToken(id), "{\"name\": \"Not A Name\", \"error\": \"x\"}")).has(t, http.StatusBadRequest)
	a.do(toolReq(id, a.taskToken(id), "{\"name\": \"wiki\", \"error\": \"bash: line 1: openwiki: command not found\\nsecond\"}")).has(t, http.StatusNoContent)
	want := "tool not started: The declared tool wiki did not start: bash: line 1: openwiki: command not found. The agent runs without it."
	if got := notesOfApp(t, a, id); len(got) != 1 || got[0] != want {
		t.Errorf("notes %q, want %q", got, want)
	}
}

func notesOfApp(t *testing.T, a *app, id string) []string {
	t.Helper()
	return notesOf(t, &replica{app: a}, domain.TaskID(id), domain.PhaseToolNotStarted)
}
