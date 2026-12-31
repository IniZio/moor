package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func taskSpecPath(id domain.TaskID) string { return "/api/boxes/t" + string(id) + "/spec" }

func (h heldRig) putTaskSpec(person string, id domain.TaskID, base int, text string) reply {
	b, _ := json.Marshal(map[string]any{"base": base, "text": text})
	return h.do(req{method: http.MethodPut, path: taskSpecPath(id), person: person, json: true, body: string(b)})
}

func withoutLastRule(t *testing.T, p wire.Policy) string {
	t.Helper()
	p.Rules, p.Version = p.Rules[:len(p.Rules)-1], 0
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestATaskBoxsProxyIsGivenTheTasksPolicyUnchangedThenItsLinesLast(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, ""))
	tk := newTokens(h.key)
	box, desk := tk.mint("41", domain.BoxProxy), tk.mint("41", domain.DeskProxy)
	was := h.policyOf(t, "41", box)
	h.putTaskSpec("kai", "41", 0, boxDocs).has(t, http.StatusOK)
	p := h.policyOf(t, "41", box)
	if !reachesGitHub(p) || !boxLine(p, "docs.example.org") || p.Version != was.Version+1 || p.SpecVersion != was.SpecVersion {
		t.Fatalf("after a save the task's Box proxy is given %+v at version %d spec %d, want the task's access and the line at %d, spec %d", p.Rules, p.Version, p.SpecVersion, was.Version+1, was.SpecVersion)
	}
	was.Version = 0
	if wasJSON, _ := json.Marshal(was); len(p.Rules) != len(was.Rules)+1 || p.Rules[len(p.Rules)-1].Hosts[0] != "docs.example.org" || withoutLastRule(t, p) != string(wasJSON) {
		t.Errorf("the line is not added last to an otherwise unchanged policy: %+v", p.Rules)
	}
	if coversHost(h.policyOf(t, "41", desk), "docs.example.org") {
		t.Error("the desk proxy is given the Box's line")
	}
}

func TestATaskBoxsLinesAreItsStartersAloneAndAnEventTasksAreNobodys(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, ""), fromSpec(working("42", domain.Running, ""), "check"))
	h.putTaskSpec("Mia", "41", 0, boxDocs).has(t, http.StatusForbidden, domain.ErrNotBoxOwner.Error())
	h.do(get("Mia", taskSpecPath("41"))).has(t, http.StatusForbidden)
	for _, who := range []string{"kai", "Mia"} {
		h.putTaskSpec(who, "42", 0, boxDocs).has(t, http.StatusForbidden, domain.ErrNotBoxOwner.Error())
		h.do(get(who, taskSpecPath("42"))).has(t, http.StatusForbidden)
	}
	h.do(get("kai", taskSpecPath("41"))).has(t, http.StatusOK)
}

func TestATaskBoxsLinesAreRefusedOnceItsBoxIsGoneOrWhenItHasNone(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("43", domain.Cancelled, ""), working("44", domain.Running, h.b.Key))
	for _, id := range []domain.TaskID{"43", "44", "99"} {
		h.do(get("kai", taskSpecPath(id))).has(t, http.StatusNotFound)
		h.putTaskSpec("kai", id, 0, boxDocs).has(t, http.StatusNotFound)
	}
	if _, err := h.store.LatestTaskSpec(context.Background(), domain.BoxSpecFile("43")); err == nil {
		t.Error("a refused save left lines for a Box that is gone")
	}
}

func TestAHeldBoxNamedLikeATaskTakesOnlyItsMakersLines(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	task := working("41", domain.Running, "")
	task.StartedBy = "Mia"
	h.seed(task)
	now := time.Now()
	named, err := h.store.MakeBox(context.Background(), domain.Box{Owner: "kai", Name: "t41", Host: "build-1", State: domain.HeldBoxRunning, CreatedAt: now, ChangedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	tk := newTokens(h.key)
	held, own := tk.mint(named.Key, domain.BoxProxy), tk.mint("41", domain.BoxProxy)
	h.putTaskSpec("kai", "41", 0, boxDocs).has(t, http.StatusOK)
	h.putTaskSpec("Mia", "41", 0, "permissions:\n  hosts:\n    - status.example.org\n").has(t, http.StatusOK)
	if p := h.policyOf(t, named.Key, held); !boxLine(p, "docs.example.org") || coversHost(p, "status.example.org") {
		t.Errorf("kai's Box t41 is given %+v, want kai's line alone", p.Rules)
	}
	if p := h.policyOf(t, "41", own); !boxLine(p, "status.example.org") || coversHost(p, "docs.example.org") {
		t.Errorf("Mia's task 41 is given %+v, want Mia's line alone", p.Rules)
	}
}
