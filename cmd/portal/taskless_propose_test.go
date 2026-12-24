package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheSameCallOverANewerVersionOfASavedTaskIsASecondProposalOverIt(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	args := map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}
	if text, isErr := p.proposes(p.svc, args); isErr || text != proposedAnswer {
		t.Fatalf("error %v, %q", isErr, text)
	}
	moved := strings.Replace(evidenceSpec, "Show evidence for", "Prove it for", 1)
	if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: proposedSaved, Base: 1, Text: moved, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	want := "Proposed a change to saved task pr-evidence over v2. A person applies or drops it at /inbox?item=ask-2\n"
	if text, isErr := p.proposes(p.svc, args); isErr || text != want {
		t.Fatalf("over v2: error %v, %q, want %q", isErr, text, want)
	}
	list, err := p.store().Asks(context.Background(), "")
	if err != nil || len(list) != 2 || list[0].Key == list[1].Key || list[0].Spec.Base != 1 || list[1].Spec.Base != 2 {
		t.Errorf("the asks are %+v (%v), want two, over v1 and over v2, under two keys", list, err)
	}
	if text, isErr := p.proposes(p.svc, args); isErr || text != want {
		t.Errorf("the call again over v2: error %v, %q, want the second proposal %q", isErr, text, want)
	}
	if list, _ := p.store().Asks(context.Background(), ""); len(list) != 2 {
		t.Errorf("the call again made %d asks, want 2", len(list))
	}
}

func TestAProposalThatAddsAHiddenCharacterIsRefusedAtTheLineItAdds(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	hidden := strings.Replace(evidenceSpec, "Show evidence for", "Show evidence"+string(rune(0x202e))+" for", 1)
	line := 1 + strings.Count(hidden[:strings.IndexRune(hidden, rune(0x202e))], "\n")
	want := hiddenLineWords + strconv.Itoa(line) + "\n"
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Reword", "text": hidden}); !isErr || text != want {
		t.Errorf("error %v, %q, want a refusal %q", isErr, text, want)
	}
	if list, _ := p.store().Asks(context.Background(), ""); len(list) != 0 {
		t.Errorf("a refused text kept %d asks", len(list))
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

const hiddenLineWords = "a line the proposal adds holds a character that does not show, on line "

func TestASavedTaskThatHoldsAHiddenCharacterTakesAProposalOfAnotherKeyButNotOneThatKeepsItOnAChangedLine(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	zw := string(rune(0x200b))
	held := strings.Replace(evidenceSpec, "Show evidence for", "Show"+zw+" evidence for", 1)
	if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: proposedSaved, Base: 1, Text: held, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	same := strings.Replace(held, "Show"+zw+" evidence for", "Show"+zw+" plain evidence for", 1)
	line := 1 + strings.Count(same[:strings.Index(same, zw)], "\n")
	want := hiddenLineWords + strconv.Itoa(line) + "\n"
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Reword", "text": same}); !isErr || text != want {
		t.Errorf("a changed line that keeps the character: error %v, %q, want a refusal %q", isErr, text, want)
	}
	other := strings.Replace(held, "types: [opened, synchronize]", "types: [opened]", 1)
	wantKept := "Proposed a change to saved task pr-evidence over v2. A person applies or drops it at /inbox?item=ask-1\n"
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Run once", "text": other}); isErr || text != wantKept {
		t.Errorf("another key: error %v, %q, want %q", isErr, text, wantKept)
	}
}
