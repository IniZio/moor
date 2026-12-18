package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const (
	advisoryHost = "advisories.example.org"
	sweepFile    = "tasks/cve-sweep.yaml"
	advisorySpec = "name: CVE sweep\non:\n  workflow_dispatch: {}\nprompt: Sweep the advisories.\npermissions:\n  hosts:\n" +
		"    - " + advisoryHost + "\n    - api.github.com: [\"GET /advisories/**\"]\n"
)

// sweepTask seeds task id running from v1 of a saved spec whose permissions list text's hosts.
func (a *app) sweepTask(id, text string) domain.Task {
	a.t.Helper()
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: sweepFile, Text: text, By: "Ken"}); err != nil {
		a.t.Fatal(err)
	}
	tk := fromSpec(seeded(id, 5, domain.Running, "Mia"), "cve-sweep")
	tk.SpecVersion = 1
	a.seed(tk)
	return tk
}

func TestATaskSpecHostReachesItsTasksBoxWithNoCredentialAndNoOtherHost(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.sweepTask("51", advisorySpec)
	p := a.boxPolicy(tk, "51")
	got := rulesFor(p, advisoryHost)
	if len(got) != 1 || got[0].Credential != "" || !slices.Equal(got[0].Allow, []string{"GET|HEAD /**"}) {
		t.Fatalf("%s rules %+v, want one read-only rule with no credential", advisoryHost, got)
	}
	if got := rulesFor(p, "other.example.org"); len(got) != 0 {
		t.Fatalf("a host the spec does not list has rules %+v", got)
	}
	forge := rulesFor(p, "api.github.com")
	if i := slices.IndexFunc(forge, func(r wire.PolicyRule) bool { return slices.Equal(r.Allow, []string{"GET /advisories/**"}) }); i < 0 || forge[i].Credential != "" {
		t.Fatalf("api.github.com rules %+v, want the advisories path line with no credential", forge)
	}
	desk := a.do(asProxy(http.MethodGet, "/internal/policy/51", tk.mint("51", domain.DeskProxy), ""))
	desk.lacks(t, advisoryHost)
}

func TestAnAppliedProposalThatAddsAHostReachesTheRunningTasksNextPolicyRead(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	v1 := a.startOwn("61")
	before := a.boxPolicy(tk, "61")
	if got := rulesFor(before, advisoryHost); len(got) != 0 {
		t.Fatalf("before the proposal the task reaches %s: %+v", advisoryHost, got)
	}
	v2 := strings.Replace(v1, "permissions:\n", "permissions:\n  hosts: ["+advisoryHost+"]\n", 1)
	if text, isErr := a.propose("61", map[string]any{"why": "Read the advisories", "task_spec": v2}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	ask := a.taskSpecAsks("61")[0].ID
	card := a.do(get("Mia", "/tasks/61"))
	card.has(t, http.StatusOK, "Adds host "+advisoryHost+": GET|HEAD /**", "Its permissions reach this task once applied.")
	card.lacks(t, "Its other changes are saved")
	a.answerAsk("61", ask, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	if line := a.storedAsk("61", ask).AnswerLine(); !strings.Contains(line, "this run has its access now: Adds host "+advisoryHost+": GET|HEAD /**.") {
		t.Errorf("the agent is told %q, want the host it now reaches", line)
	}
	after := a.boxPolicy(tk, "61")
	if got := rulesFor(after, advisoryHost); len(got) != 1 || got[0].Credential != "" {
		t.Fatalf("after the Apply %s rules %+v, want one with no credential", advisoryHost, got)
	}
	if after.SpecVersion <= before.SpecVersion {
		t.Fatalf("spec version %d after the Apply, %d before: a running proxy keeps the older policy", after.SpecVersion, before.SpecVersion)
	}
}

func TestABadHostInATaskSpecIsRefusedAtSaveWithItsLine(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	text := strings.Replace(advisorySpec, advisoryHost, "bad host!", 1)
	body, _ := json.Marshal(map[string]any{"base": 0, "text": text})
	got := a.do(req{method: http.MethodPut, path: "/api/task-specs/cve-sweep", person: "Mia", json: true, body: string(body)})
	got.has(t, http.StatusUnprocessableEntity, `"line":7`, "bad host!")
}

// A spec with no hosts leaves the Box policy as it was before task specs listed hosts.
func TestATaskSpecWithNoHostsLeavesTheBoxPolicyAsItWas(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.startOwn("61")
	a.sweepTask("51", "name: CVE sweep\non:\n  workflow_dispatch: {}\nprompt: Sweep the advisories.\n")
	got := map[string]wire.Policy{}
	for _, id := range []domain.TaskID{"41", "51", "61"} {
		got[string(id)] = a.boxPolicy(tk, id)
	}
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/nohosts-policy.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(b)+"\n" != string(want) {
		t.Fatalf("the Box policies with no task hosts moved:\n%s", b)
	}
}

func TestTheStartRecordNamesTheHostsTheTaskSpecGranted(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	tk := a.sweepTask("51", advisorySpec)
	none := func(context.Context, domain.Repo) (domain.WarmHead, error) { return domain.WarmHead{}, nil }
	l, err := taskLocks(a.store(), fixedSource{}, none)(context.Background(), tk, domain.Lock{Unknown: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{advisoryHost + ": GET|HEAD /**", "api.github.com: GET /advisories/**"}
	if !slices.Equal(l.Hosts, want) {
		t.Fatalf("the start record holds hosts %q, want %q", l.Hosts, want)
	}
}
