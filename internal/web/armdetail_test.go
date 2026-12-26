package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// withTry is a view of task 9 that a Try measured, with the three panels of its arm.
func withTry() runView {
	v := runView{}
	v.Row.ID = "9"
	v.Try = &armDetailView{
		Tasks:     armTasksOf(armOf188, true, threeArmTasks(), nil),
		Made:      armMadeOf("9", shopArm(), notBilling),
		Proposals: armProposalsOf([]domain.KeptProposal{filesProposal("Add a case.", "cases/a.md")}, "oursky/os-agent", true, savedTaskOf),
	}
	return v
}

func TestTheTryTabIsTheLastOfAViewWithATryAndNoOtherViewHasIt(t *testing.T) {
	got := withTry().tabs()
	if len(got) == 0 || got[len(got)-1] != partTry {
		t.Errorf("tabs = %v, want the Try tab last", got)
	}
	withResult := withTry()
	withResult.Outputs = oneOutput(resultView{Name: "v1"})
	if got := withResult.tabs(); !slices.Equal(got[len(got)-2:], []string{partResult, partTry}) {
		t.Errorf("tabs = %v, want Try after Result", got)
	}
	if got := (runView{}).tabs(); slices.Contains(got, partTry) {
		t.Errorf("a task no Try measured has tabs %v", got)
	}
}

func TestTheStripLinksTheTryTabAndTheTryPaneShowsOnlyWhenPicked(t *testing.T) {
	v := withTry()
	html := drawBody(t, v, partAgent)
	for _, want := range []string{`href="/tasks/9/try" data-tab="try"`, `>Try</a>`, `<div class="mo-run-pane" data-part="try" hidden>`} {
		if !strings.Contains(html, want) {
			t.Errorf("the body lacks %s", want)
		}
	}
	html = drawBody(t, v, partTry)
	if !strings.Contains(html, `<div class="mo-run-pane" data-part="try">`) || !strings.Contains(html, `<div class="mo-run-pane" data-part="agent" hidden>`) {
		t.Errorf("with Try picked the Try pane is hidden or Agent is not:\n%s", html)
	}
}

func TestTheTryPaneHoldsTheBackLinkTheCaseAndThePanelsInOrderAndNotTheAgentsScreen(t *testing.T) {
	html := drawBody(t, withTry(), partTry)
	_, pane, ok := strings.Cut(html, `data-part="try"`)
	if !ok {
		t.Fatal("no Try pane")
	}
	last := -1
	for _, want := range []string{`href="/tries/188"`, "cand of https://github.com/acme/shop/pull/129", `id="arm-tasks"`, `id="arm-made"`, `id="arm-proposals"`} {
		i := strings.Index(pane, want)
		if i < 0 {
			t.Fatalf("the Try pane lacks %s:\n%s", want, pane)
		}
		if i < last {
			t.Errorf("%s comes before the part above it", want)
		}
		last = i
	}
	if strings.Contains(pane, `id="term"`) {
		t.Error("the Try pane draws the agent's screen")
	}
}

func TestAnAddressOfTheTryTabForATaskWithoutOneGoesToTheTabThePageOpensOn(t *testing.T) {
	v := runView{}
	if got, want := v.missingTab(partTry), v.tabOf(""); got == "" || got != want {
		t.Errorf("/try goes to %q, want %q", got, want)
	}
	v.Row.ID = "9"
	html := drawBody(t, v, partTry)
	if strings.Contains(html, `data-part="try"`) || strings.Contains(html, `data-tab="try"`) {
		t.Errorf("a view with no Try draws a Try pane or tab:\n%s", html)
	}
	if got := withTry().missingTab(partTry); got != "" {
		t.Errorf("a view with a Try sends /try to %q", got)
	}
}
