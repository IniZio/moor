package web

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	shopCopy = "copy of acme/shop ready in 41 s, 212 MB"
	shopStep = "Copy of acme/shop"
	homeCopy = "copy of acme/home ready in 2.5 s, 1.0 MB"
	homeStep = "Copy of acme/home"
)

// copyNamesOf are the names of the set-up steps that tell a copy is ready.
func copyNamesOf(steps []stepView) []string {
	var out []string
	for _, s := range steps {
		if strings.HasPrefix(s.Name, "Copy of ") {
			out = append(out, s.Name)
		}
	}
	return out
}

func TestACopyReadyNoteIsASetUpStepRightAfterTheCheckOutStep(t *testing.T) {
	steps := setupWith(t, (&script{id: "145"}).setUp().note(sec(29), shopCopy, ""))
	i := slices.IndexFunc(steps, func(s stepView) bool { return s.Name == shopStep })
	if i < 1 || steps[i-1].Name != "Check out example-org/shop-web" {
		t.Fatalf("steps = %+v, want %q right after the check-out step", steps, shopStep)
	}
	s := steps[i]
	if s.Mark != domain.GroupDone || s.Dur != "41s" || s.At != "" || !slices.Equal(s.Log, []string{shopCopy}) {
		t.Errorf("the copy step = %+v, want done, 41s, no clock time and the note's text as its log", s)
	}
	if s.Dur != words(41*time.Second) {
		t.Errorf("the copy step's time %q is not the ledger's form %q", s.Dur, words(41*time.Second))
	}
}

func TestACopyStepShowsItsTimeAsTheOtherStepsDo(t *testing.T) {
	for note, want := range map[string]string{
		"copy of acme/shop ready in 2.5 s, 1.0 MB":   words(2500 * time.Millisecond),
		"copy of acme/shop ready in 3 min 5 s, 5 GB": "3m 05s",
		"copy of acme/shop ready in 1 h, 5 GB":       "1h 00m",
	} {
		var got []stepView
		for _, st := range setupWith(t, (&script{id: "145"}).setUp().note(sec(29), note, "")) {
			if st.Name == shopStep {
				got = append(got, st)
			}
		}
		if len(got) != 1 || got[0].Dur != want || !slices.Equal(got[0].Log, []string{note}) {
			t.Errorf("%q: steps %+v, want one with the time %q and the note as its log", note, got, want)
		}
	}
}

func TestACopyNoteWithATimeNoOneCanReadStillGetsItsRowWithNoTime(t *testing.T) {
	note := "copy of acme/shop ready in soon, 212 MB"
	var got []stepView
	for _, st := range setupWith(t, (&script{id: "145"}).setUp().note(sec(29), note, "")) {
		if st.Name == shopStep {
			got = append(got, st)
		}
	}
	if len(got) != 1 || got[0].Dur != "" || got[0].Mark != domain.GroupDone || got[0].At != "" || !slices.Equal(got[0].Log, []string{note}) {
		t.Errorf("steps %+v, want one done row with no time and the note as its log", got)
	}
}

func TestTheCopyStepsFollowTheGitCacheStepAndComeBeforeTheRestOfSetUp(t *testing.T) {
	s := (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, cacheUses[0].use.Detail()).note(sec(30), shopCopy, "")
	var names []string
	for _, st := range setupWith(t, s) {
		names = append(names, st.Name)
	}
	i := slices.Index(names, shopStep)
	if i < 2 || names[i-1] != gitCacheStepName || names[i-2] != "Check out example-org/shop-web" || names[i+1] != "Send the prompt" {
		t.Errorf("steps = %q", names)
	}
}

func TestEveryCopyReadyNoteIsAStepInTheOrderTheyCame(t *testing.T) {
	two := (&script{id: "145"}).setUp().note(sec(29), shopCopy, "").note(sec(30), homeCopy, "")
	if got, want := copyNamesOf(setupWith(t, two)), []string{shopStep, homeStep}; !slices.Equal(got, want) {
		t.Errorf("two repositories: steps %q, want %q", got, want)
	}
	again := (&script{id: "145"}).setUp().note(sec(29), shopCopy, "").note(sec(30), homeCopy, "").note(sec(30), shopCopy, "")
	if got, want := copyNamesOf(setupWith(t, again)), []string{shopStep, homeStep, shopStep}; !slices.Equal(got, want) {
		t.Errorf("a repository opened twice: steps %q, want %q", got, want)
	}
}

func TestATaskWithNoCopyReadyNoteHasNoCopyStep(t *testing.T) {
	if got := copyNamesOf(setupWith(t, (&script{id: "145"}).setUp())); len(got) != 0 {
		t.Errorf("copy steps = %q", got)
	}
}

func TestANoteThatIsNotACopyReadyNoteIsNoStep(t *testing.T) {
	for name, text := range map[string]string{
		"no colon and other words":      "pulling the image",
		"the words after its start":     "setup: copy of acme/shop ready in 41 s, 212 MB",
		"the words with no colon":       "see the copy of acme/shop ready in 41 s, 212 MB",
		"a copy that is not yet ready":  "copy of acme/shop broke",
		"a copy note with detail after": "copy of acme/shop ready in 41 s, 212 MB: more",
	} {
		s := (&script{id: "145"}).setUp().note(sec(29), text, "")
		for _, st := range setupWith(t, s) {
			if strings.Contains(strings.ToLower(st.Name), "copy of") {
				t.Errorf("%s: a step named %q for the note %q", name, st.Name, text)
			}
		}
	}
}

func TestACopyNoteChangesNoOtherSetUpStep(t *testing.T) {
	base := (&script{id: "145"}).setUp()
	with := (&script{id: "145"}).setUp().note(sec(29), shopCopy, "").note(sec(30), homeCopy, "")
	var kept []stepView
	for _, st := range setupWith(t, with) {
		if !strings.HasPrefix(st.Name, "Copy of ") {
			kept = append(kept, st)
		}
	}
	want := setupWith(t, base)
	if len(kept) != len(want) {
		t.Fatalf("steps without the copy steps = %+v, want %+v", kept, want)
	}
	for i := range want {
		if kept[i].Name != want[i].Name || kept[i].Mark != want[i].Mark || kept[i].Dur != want[i].Dur || kept[i].At != want[i].At {
			t.Errorf("step %d = %+v, want %+v", i, kept[i], want[i])
		}
	}
}

// Drawn as Activity does, the page holds the copy's text once.
func TestTheActivityPaneHoldsTheCopyReadyRowOnce(t *testing.T) {
	v := buildRun(taskIn("7", domain.Running), new(script).setUp().note(sec(29), shopCopy, "").rows, start.Add(min2(2, 0)))
	html := drawBody(t, v, "setup")
	if n := strings.Count(html, shopStep); n != 1 {
		t.Errorf("the page holds %q %d times:\n%s", shopStep, n, html)
	}
	if !strings.Contains(html, "41s") {
		t.Errorf("the page holds no 41s for the copy:\n%s", html)
	}
}
