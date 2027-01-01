package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	boxTwo     = "permissions:\n  hosts:\n    - docs.example.org\n    - status.example.org\n"
	boxWider   = boxDocs + "    - fonts.example.com\n"
	boxNarrows = "Took effect: v2 of this Box's lines is saved. It gives no more access, so no person applies it.\n"
	boxWidens  = "Proposed a change to this Box's lines over v1. It gives more access, so only the Box's maker applies or drops it, on the task page or, when the task has a Slack thread, on its card there; " +
		"the decision arrives as a message that starts \"moor answer to ask 1:\". End your turn to wait for it, or carry on with work that does not need it.\n"
)

// boxTask is held rig h with task 41, which kai started, working in kai's Box, whose lines are v1 holding text.
func boxTask(t *testing.T, text string) heldRig {
	t.Helper()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, h.b.Key))
	h.handOver(h.b.Key, "", "41")
	h.savedSpec(t, 0, text)
	return h
}

func (h heldRig) proposesBox(text string) (string, bool) {
	h.t.Helper()
	return h.propose("41", map[string]any{"why": "Change the Box's lines\nfor the docs", "target": "box", "text": text})
}

func (h heldRig) boxAsk(t *testing.T) domain.Ask {
	t.Helper()
	list, err := h.store.Asks(context.Background(), "41")
	if err != nil || len(list) != 1 {
		t.Fatalf("task 41 holds asks %+v, %v, want one", list, err)
	}
	return list[0]
}

func (h heldRig) answerBox(who string, ask int64, answer string) reply {
	path := "/api/tasks/41/asks/" + strconv.FormatInt(ask, 10) + "/answer"
	return h.do(req{method: http.MethodPost, path: path, person: who, json: true, body: `{"answer":"` + answer + `"}`})
}

func TestAnAgentsNarrowingOfItsBoxsLinesTakesEffectWithNoPerson(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxTwo)
	if text, isErr := h.proposesBox(boxDocs); isErr || text != boxNarrows {
		t.Fatalf("error %v, %q, want %q", isErr, text, boxNarrows)
	}
	v := h.boxLines(t, h.b.Key)
	if v.N != 2 || v.Text != boxDocs || v.SavedBy != domain.BoxAgent || !strings.Contains(v.Note, "task 41") {
		t.Fatalf("the Box's lines are v%d by %s noted %q:\n%s\nwant v2 by the agent, noting task 41", v.N, v.SavedBy, v.Note, v.Text)
	}
	if list, err := h.store.Asks(context.Background(), "41"); err != nil || len(list) != 0 {
		t.Errorf("a narrowing opened asks %+v, %v, want none", list, err)
	}
	if p := h.policyOf(t, h.b.Key, h.box); coversHost(p, "status.example.org") || !boxLine(p, "docs.example.org") {
		t.Errorf("after the narrowing the Box is given %+v, want docs.example.org alone of its lines", p.Rules)
	}
	want := "Nothing changed: the proposed lines are the same as v2 of this Box's lines.\n"
	if text, isErr := h.proposesBox(boxDocs); isErr || text != want || h.boxLines(t, h.b.Key).N != 2 {
		t.Errorf("the same lines again answered %v, %q, want %q and no new version", isErr, text, want)
	}
}

func TestAWideningOfABoxsLinesWaitsForItsMaker(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxDocs)
	if text, isErr := h.proposesBox(boxWider); isErr || text != boxWidens {
		t.Fatalf("error %v, %q, want %q", isErr, text, boxWidens)
	}
	a := h.boxAsk(t)
	if a.Kind != domain.AskPropose || a.Spec == nil || a.Spec.Kind() != domain.BoxKind || a.Spec.Base != 1 || a.Spec.Text != boxWider {
		t.Fatalf("the ask is %+v with %+v, want a proposal of the Box's lines over v1", a, a.Spec)
	}
	if v := h.boxLines(t, h.b.Key); v.N != 1 {
		t.Errorf("a widening saved v%d before its maker applied it", v.N)
	}
	h.do(get("kai", "/tasks/41")).has(t, http.StatusOK, "fonts.example.com", "Apply")
	h.answerBox("kai", a.ID, domain.DropAnswer).has(t, http.StatusOK)
	if v := h.boxLines(t, h.b.Key); v.N != 1 || strings.Contains(v.Text, "fonts") {
		t.Errorf("a dropped widening left the lines at v%d:\n%s", v.N, v.Text)
	}
}

func TestOnlyTheBoxsMakerAppliesAWiderLine(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxDocs)
	if _, isErr := h.proposesBox(boxWider); isErr {
		t.Fatal("the widening was refused")
	}
	a := h.boxAsk(t)
	h.answerBox("Mia", a.ID, domain.ApplyAnswer).has(t, http.StatusConflict, domain.ErrNotBoxOwner.Error())
	if v := h.boxLines(t, h.b.Key); v.N != 1 {
		t.Fatalf("an Apply by someone other than the maker saved v%d", v.N)
	}
	h.answerBox("kai", a.ID, domain.ApplyAnswer).has(t, http.StatusOK)
	if v := h.boxLines(t, h.b.Key); v.N != 2 || v.Text != boxWider || v.SavedBy != "kai" {
		t.Errorf("the maker's Apply left v%d by %s:\n%s\nwant v2 by kai", v.N, v.SavedBy, v.Text)
	}
	if !boxLine(h.policyOf(t, h.b.Key, h.box), "fonts.example.com") {
		t.Error("the Box proxy is not given the applied line")
	}
}

func TestABoxAnEventStartedTakesNoProposal(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	task := working("42", domain.Running, "")
	task.StartedBy = domain.EventStarterPrefix + "github"
	h.seed(task)
	text, isErr := h.propose("42", map[string]any{"why": "Narrow", "target": "box", "text": boxDocs})
	if want := "an event started this Box, so its lines take no proposal: change them through this repository's settings\n"; !isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
	if v, err := h.store.LatestTaskSpec(context.Background(), domain.BoxSpecFile("42")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the event's Box has lines v%d, %v", v.N, err)
	}
}

func TestAProposalPastTheCeilingIsRefusedWithItsLine(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxDocs)
	for host, why := range map[string]string{"api.openai.com": "line 4:", "api.example.com": "staging"} {
		text, isErr := h.proposesBox(boxDocs + "    - " + host + "\n")
		if !isErr || !strings.Contains(text, host) || !strings.Contains(text, why) {
			t.Errorf("%s: error %v, %q, want a refusal naming the host and %q", host, isErr, text, why)
		}
	}
	if v := h.boxLines(t, h.b.Key); v.N != 1 {
		t.Errorf("a refused proposal saved v%d", v.N)
	}
	if list, _ := h.store.Asks(context.Background(), "41"); len(list) != 0 {
		t.Errorf("a refused proposal opened %+v", list)
	}
}

func TestAProposalThatIsNotBoxLinesIsRefusedWithAnExampleAndACeilingRefusalIsNot(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxDocs)
	text, isErr := h.proposesBox("permissions:\n  hosts: {a: b}\n")
	if !isErr || !strings.Contains(text, "; lines look like:\n"+domain.BoxLinesExample) {
		t.Errorf("error %v, %q, want a refusal that ends with the example of Box lines", isErr, text)
	}
	for _, host := range []string{"api.example.com", "api.openai.com"} {
		if text, isErr := h.proposesBox(boxDocs + "    - " + host + "\n"); !isErr || strings.Contains(text, domain.BoxLinesExample) {
			t.Errorf("%s: error %v, %q, want a refusal with no example", host, isErr, text)
		}
	}
}

func TestReadingEmptyBoxLinesShowsAnExampleOfAHostAndAGrant(t *testing.T) {
	t.Parallel()
	read := map[string]any{"target": "box"}
	empty := newHeldRig(t)
	empty.seed(working("41", domain.Running, empty.b.Key))
	empty.handOver(empty.b.Key, "", "41")
	if text, isErr := empty.propose("41", read); isErr || !strings.Contains(text, "They are empty; lines look like this:\n```yaml\n"+domain.BoxLinesExample+"```") {
		t.Errorf("read of empty lines: error %v, %q, want the example", isErr, text)
	}
	if text, isErr := boxTask(t, boxDocs).propose("41", read); isErr || strings.Contains(text, domain.BoxLinesExample) {
		t.Errorf("read of lines with a host: error %v, %q, want no example", isErr, text)
	}
}

func TestABoxAskWhoseLinesChangedSinceIsStale(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxDocs)
	if _, isErr := h.proposesBox(boxWider); isErr {
		t.Fatal("the widening was refused")
	}
	a := h.boxAsk(t)
	h.savedSpec(t, 1, boxTwo)
	h.answerBox("kai", a.ID, domain.ApplyAnswer).has(t, http.StatusConflict, "stale", "this Box's lines moved on to v2")
	if v := h.boxLines(t, h.b.Key); v.N != 2 || v.Text != boxTwo {
		t.Errorf("a stale Apply left v%d:\n%s\nwant v2 as kai saved it", v.N, v.Text)
	}
	if got := h.boxAsk(t); got.Answer != domain.StaleAnswer {
		t.Errorf("the ask ended as %q, want %q", got.Answer, domain.StaleAnswer)
	}
}

func TestABoxAskIsNeverReadAsASavedTask(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxDocs)
	if _, isErr := h.proposesBox(boxWider); isErr {
		t.Fatal("the widening was refused")
	}
	a := h.boxAsk(t)
	if a.Spec.Kind().OfTaskSpec() || a.DocNoun() != "this Box's lines" {
		t.Fatalf("the Box ask reads as %s, %q", a.Spec.Kind(), a.DocNoun())
	}
	h.answerBox("kai", a.ID, domain.ApplyAnswer).has(t, http.StatusOK)
	live, err := h.store.LiveTaskSpecs(context.Background())
	if err != nil || slices.ContainsFunc(live, func(s domain.StoredSpec) bool { return !strings.HasPrefix(s.File, domain.SavedSpecDir) }) {
		t.Errorf("after the Apply the saved tasks are %+v, %v, want no Box's lines among them", live, err)
	}
	h.do(get("kai", "/api/task-specs")).lacks(t, "box/", "fonts.example.com")
	if got := h.loadTask("41"); got.SpecVersion != 0 || got.Spec != nil {
		t.Errorf("the Apply moved task 41 to spec %+v v%d", got.Spec, got.SpecVersion)
	}
}
