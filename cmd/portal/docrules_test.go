package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// docKind is one of the two documents of a task that is not the settings: its target, the edit that proposes a change
// of it, the head of the tool's answer to a proposal over v1, and how the rig readies, reads and moves it on.
type docKind struct {
	target string
	edits  []map[string]any
	head   string
	// ready makes task id, which by started, a task that can propose the document, and gives the text of its v1.
	ready func(s *settingsRig, id string, by domain.Person) string
	// moveOn saves a version 2 of the document that task id proposes a change of: v1 with the line extra after it.
	moveOn func(s *settingsRig, id, extra string)
}

var docKinds = []docKind{
	{
		target: "repo_spec",
		edits:  []map[string]any{{"key": "setup", "value": "make setup"}},
		head:   "Proposed a change to this repository's settings over v1. ",
		ready: func(s *settingsRig, id string, by domain.Person) string {
			if s.latestRepoSpecN() == 0 {
				s.saveSpec(shopWeb, 0, specFonts)
			}
			s.startsTask(id, by)
			return specFonts
		},
		moveOn: func(s *settingsRig, _, extra string) { s.saveSpec(shopWeb, 1, specFonts+extra) },
	},
	{
		target: "task_spec",
		edits:  []map[string]any{{"key": "prompt", "value": "Look around twice"}},
		head:   "Proposed a change to this task's stored prompt over v1. ",
		ready: func(s *settingsRig, id string, by domain.Person) string {
			s.startOwnBy(id, by)
			v1, err := s.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile(domain.TaskID(id)))
			if err != nil || v1.N != 1 {
				s.t.Fatalf("own spec of %s: %+v, %v", id, v1, err)
			}
			return v1.Text
		},
		moveOn: func(s *settingsRig, id, extra string) {
			file := domain.OwnSpecFile(domain.TaskID(id))
			v1, err := s.store().LatestTaskSpec(context.Background(), file)
			if err != nil {
				s.t.Fatal(err)
			}
			if _, err := s.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Base: 1, Text: v1.Text + extra, By: "Ken"}); err != nil {
				s.t.Fatal(err)
			}
		},
	},
}

func (s *settingsRig) latestRepoSpecN() int {
	s.t.Helper()
	v, err := s.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		s.t.Fatal(err)
	}
	return v.N
}

func (k docKind) args(more map[string]any) map[string]any {
	args := map[string]any{"target": k.target, "why": filesNote, "edits": k.edits}
	for key, v := range more {
		args[key] = v
		if v == nil {
			delete(args, key)
		}
	}
	return args
}

func TestAProposalOfTheRepositorySpecOrOfTheTasksOwnSpecIsRefusedForACharacterThatDoesNotShowOnAnAddedLineAndKeepsNothing(t *testing.T) {
	t.Parallel()
	for _, k := range docKinds {
		s := newSettingsRig(t)
		v1 := k.ready(s, "31", s.who("3001"))
		hidden := v1 + "# note" + string(rune(0x202e)) + "\n"
		line := 1 + strings.Count(hidden[:strings.IndexRune(hidden, rune(0x202e))], "\n")
		text, isErr := s.taskProposes("31", k.args(map[string]any{"edits": nil, "text": hidden}))
		if want := hiddenLineWords + strconv.Itoa(line) + "\n"; !isErr || text != want {
			t.Errorf("%s: error %v, %q, want %q", k.target, isErr, text, want)
		}
		if got := s.asksOf("31"); len(got) != 0 {
			t.Errorf("%s: the refused call kept %+v", k.target, got)
		}
		if st := s.loadTask("31").State; st != domain.Running {
			t.Errorf("%s: the task is %s, want it still running", k.target, st)
		}
	}
}

func TestAHiddenCharacterAlreadyInTheRepositorySpecOrTheTasksOwnSpecDoesNotRefuseAProposalOnOtherLines(t *testing.T) {
	t.Parallel()
	for _, k := range docKinds {
		s := newSettingsRig(t)
		k.ready(s, "31", s.who("3001"))
		k.moveOn(s, "31", "# old"+string(rune(0x202e))+"\n")
		want := strings.Replace(k.head, "over v1", "over v2", 1)
		if text, isErr := s.taskProposes("31", k.args(nil)); isErr || !strings.HasPrefix(text, want) {
			t.Errorf("%s: error %v, %q, want it to start %q", k.target, isErr, text, want)
		}
	}
}

func TestAProposalOfTheRepositorySpecOrOfTheTasksOwnSpecThatNobodyWouldBeToldOfIsRefusedAtOnceUnlessAPersonWhoDecidesIsNamed(t *testing.T) {
	t.Parallel()
	for _, k := range docKinds {
		k.refusedForNobody(t)
	}
}

func (k docKind) refusedForNobody(t *testing.T) {
	t.Helper()
	const nobody = "nobody can decide this yet, name a person who decides in why with an @ before their login\n"
	s := newSettingsRig(t)
	k.ready(s, "31", domain.ServicePerson("nightly"))
	text, isErr := s.taskProposes("31", k.args(nil))
	if !isErr || text != nobody {
		t.Errorf("%s: error %v, %q, want %q", k.target, isErr, text, nobody)
	}
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("%s: the refused call kept %+v", k.target, got)
	}
	if st := s.loadTask("31").State; st != domain.Running {
		t.Errorf("%s: the task is %s, want it still running", k.target, st)
	}
	text, isErr = s.taskProposes("31", k.args(map[string]any{"why": filesNote + "\nAsk @ben"}))
	if isErr || !strings.HasPrefix(text, k.head) {
		t.Errorf("%s naming a person who decides: error %v, %q, want a proposal", k.target, isErr, text)
	}
	s.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1))
}

func TestTheSameCallOfATaskForTheRepositorySpecOrItsOwnSpecIsTheSameAskWhileOpenNamesTheEndedAskAndIsANewAskOverANewerVersion(t *testing.T) {
	t.Parallel()
	for _, k := range docKinds {
		k.repeated(t)
	}
}

func (k docKind) repeated(t *testing.T) {
	t.Helper()
	s := newSettingsRig(t)
	k.ready(s, "31", s.who("3001"))
	for i := range 2 {
		if text, isErr := s.taskProposes("31", k.args(nil)); isErr || !strings.HasPrefix(text, k.head) {
			t.Fatalf("%s call %d: error %v, %q, want it to start %q", k.target, i+1, isErr, text, k.head)
		}
	}
	got := s.asksOf("31")
	if len(got) != 1 || !strings.HasSuffix(got[0].Key, "@v1") || len(got[0].Key) != 16+len("@v1") {
		t.Fatalf("%s: the same call twice kept %+v, want one ask under the hash of the call and @v1", k.target, got)
	}
	k.afterTheEnd(t, s, got[0])
	k.moveOn(s, "31", "# moved on\n")
	k.overNewer(t, s)
}

// afterTheEnd drops first, which ended as a Drop, and wants the same call to name that and keep nothing more.
func (k docKind) afterTheEnd(t *testing.T, s *settingsRig, first domain.Ask) {
	t.Helper()
	s.decideFor(s.ana, first, domain.DropAnswer).has(t, http.StatusOK)
	want := "This change was proposed before as ask " + strconv.FormatInt(first.ID, 10) + ", which ended as Drop.\n"
	text, isErr := s.taskProposes("31", k.args(nil))
	if got := s.asksOf("31"); isErr || text != want || len(got) != 1 {
		t.Fatalf("%s after the Drop: error %v, %q with %d asks, want %q and still one ask", k.target, isErr, text, len(got), want)
	}
}

// overNewer wants the same call over a version 2 of the document to be a second ask under a second key.
func (k docKind) overNewer(t *testing.T, s *settingsRig) {
	t.Helper()
	text, isErr := s.taskProposes("31", k.args(nil))
	if over2 := strings.Replace(k.head, "over v1", "over v2", 1); isErr || !strings.HasPrefix(text, over2) {
		t.Fatalf("%s over v2: error %v, %q, want it to start %q", k.target, isErr, text, over2)
	}
	if got := s.asksOf("31"); len(got) != 2 || got[0].Key == got[1].Key || !strings.HasSuffix(got[1].Key, "@v2") || got[1].Spec == nil || got[1].Spec.Base != 2 {
		t.Errorf("%s: kept %+v, want a second proposal over v2 under a second key", k.target, got)
	}
}
