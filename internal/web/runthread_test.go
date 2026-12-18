package web

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func tool(s *script, id, name, title, status string) {
	s.add(min2(1, 0), domain.KindTool, domain.ToolData{ID: id, Name: name, Title: title, Status: status})
}

func TestConsecutiveToolCallsFoldToOneCountLine(t *testing.T) {
	s := new(script)
	for i, n := range []string{"Bash", "Bash", "Read", "Bash", "Read"} {
		tool(s, string(rune('a'+i)), n, n+" call", domain.ToolCompleted)
	}
	th := threadOf(nil, s.rows, nil)
	if len(th.Items) != 1 || th.Items[0].Kind != itemTools || len(th.Items[0].Tools) != 5 {
		t.Fatalf("items = %+v, want one run of five calls", th.Items)
	}
	if got, want := th.Items[0].Line, "Ran 3 commands, read 2 files"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestAMessageBreaksARunAndALoneCallKeepsItsTitle(t *testing.T) {
	s := new(script)
	tool(s, "a", "Bash", "npm test", domain.ToolCompleted)
	s.add(sec(5), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Tests pass."})
	tool(s, "b", "Edit", "Edited .nvmrc", domain.ToolCompleted)
	th := threadOf(nil, s.rows, nil)
	if got := kinds(th.Items); got != "fold agent tools" || th.Items[0].Nested[0].Line != "npm test" || th.Items[2].Line != "Edited .nvmrc" {
		t.Errorf("items = %+v", th.Items)
	}
}

func TestACallThatMovesOnTakesItsPlaceAndTheRunIsInThePresentWhileItRuns(t *testing.T) {
	s := new(script)
	tool(s, "a", "Bash", "one", domain.ToolCompleted)
	tool(s, "b", "Bash", "two", domain.ToolPending)
	if th := threadOf(nil, s.rows, nil); th.Items[0].Status != "running" || th.Items[0].Line != "Running 2 commands" {
		t.Errorf("running run = %+v", th.Items[0])
	}
	tool(s, "b", "Bash", "two", domain.ToolFailed)
	th := threadOf(nil, s.rows, nil)
	if len(th.Items) != 1 || len(th.Items[0].Tools) != 2 || th.Items[0].Status != "failed" || th.Items[0].Line != "Ran 2 commands" {
		t.Errorf("failed run = %+v", th.Items[0])
	}
}

func TestAnAgentLineReadTwiceIsOneLineAndThePlanCountsItsDoneSteps(t *testing.T) {
	s := new(script)
	s.add(0, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "first", ID: "x"})
	s.add(1, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "first", ID: "x"})
	s.add(2, domain.KindPlan, domain.PlanData{Entries: []domain.PlanEntry{{Text: "a", Status: "completed"}, {Text: "b", Status: "completed"}, {Text: "c", Status: "in_progress"}, {Text: "d", Status: "pending"}}})
	th := threadOf(nil, s.rows, nil)
	if len(th.Items) != 1 || !th.Agent {
		t.Errorf("items = %+v agent=%v", th.Items, th.Agent)
	}
	if th.Plan == nil || th.Plan.Line != "Plan · 2 of 4 done" {
		t.Fatalf("plan = %+v", th.Plan)
	}
	var states []string
	for _, e := range th.Plan.Entries {
		states = append(states, e.State)
	}
	if got := strings.Join(states, " "); got != "done done now next" {
		t.Errorf("states = %q", got)
	}
}

func TestAnAskRowMarksWhereTheAskOpened(t *testing.T) {
	s := new(script)
	s.add(0, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "before"})
	s.add(1, domain.KindAsk, domain.AskData{Ask: 4, Event: domain.AskCreated, Text: "Which?"})
	s.add(2, domain.KindAsk, domain.AskData{Ask: 4, Event: domain.AskAnswered, Text: "Which?", Answer: "this"})
	th := threadOf(nil, s.rows, nil)
	if len(th.Items) != 2 || th.Items[1].Kind != itemAsk || th.Items[1].AskID != "4" {
		t.Errorf("items = %+v", th.Items)
	}
	v := runView{Thread: th, Asks: []askView{{ID: "4"}, {ID: "9"}}}
	if got := v.unplacedAsks(); len(got) != 1 || got[0] != 1 {
		t.Errorf("unplaced = %v, want the second ask", got)
	}
}

func TestTheStatusLineSaysWhatTheTaskDoes(t *testing.T) {
	v := runView{Live: true, Facts: factsView{Harness: "claude", Dur: "3m"}}
	if got := v.statusLine(); got != "claude is working · 3m" {
		t.Errorf("working = %q", got)
	}
	v = runView{Row: rowView{Group: domain.GroupDone}, Facts: factsView{Dur: "6m"}, Containers: "Containers kept until tomorrow for follow-up."}
	if got := v.statusLine(); got != "Worked for 6m. Containers kept until tomorrow for follow-up." {
		t.Errorf("done = %q", got)
	}
}

func said(s *script, after time.Duration, text string) {
	s.add(after, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: text})
}

func kinds(items []threadItem) string {
	var out []string
	for _, it := range items {
		out = append(out, it.Kind)
	}
	return strings.Join(out, " ")
}

func TestAnEndedTurnShowsItsPersonLineOneFoldAndItsLastMessage(t *testing.T) {
	s := new(script)
	said(s, sec(10), "Looking.")
	tool(s, "a", "Bash", "ls", domain.ToolCompleted)
	tool(s, "b", "Read", "x.go", domain.ToolCompleted)
	s.add(sec(30), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Done: it works."})
	s.note(min2(4, 0), domain.PhaseTurn, "4m")
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil)
	if got := kinds(th.Items); got != "person fold agent" {
		t.Fatalf("items = %q", got)
	}
	fold := th.Items[1]
	if fold.Line != "Worked for 4m 00s · 2 steps" || kinds(fold.Nested) != "agent tools" {
		t.Errorf("fold = %q holding %q", fold.Line, kinds(fold.Nested))
	}
	if th.Items[2].Paras[0] != "Done: it works." {
		t.Errorf("last message = %v", th.Items[2].Paras)
	}
}

func TestATurnStillWorkingFoldsWhatCameBeforeItsLatestMessage(t *testing.T) {
	s := new(script)
	said(s, sec(10), "First.")
	tool(s, "a", "Bash", "ls", domain.ToolCompleted)
	tool(s, "b", "Bash", "pwd", domain.ToolCompleted)
	said(s, min2(1, 30), "Second.")
	tool(s, "c", "Edit", "Edited x", domain.ToolInProgress)
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil)
	if got := kinds(th.Items); got != "person fold agent tools" {
		t.Fatalf("items = %q", got)
	}
	if got, want := th.Items[1].Line, "2 earlier steps · 1m 30s"; got != want {
		t.Errorf("fold = %q, want %q", got, want)
	}
}

func TestAPersonLineAfterTheTurnEndedStartsTheNextTurn(t *testing.T) {
	s := new(script)
	said(s, sec(10), "Done.")
	s.note(sec(20), domain.PhaseTurn, "20s")
	s.add(sec(30), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "More please"})
	said(s, sec(40), "Sure.")
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil)
	if got := kinds(th.Items); got != "person agent person agent" {
		t.Errorf("items = %q, want two turns of no work to fold", got)
	}
}

func TestATurnWithNoWorkOfTheAgentsHasNoFold(t *testing.T) {
	s := new(script)
	s.note(sec(20), domain.PhaseTurn, "20s")
	if th := threadOf(&promptLine{Text: "Ask", At: start}, s.rows, nil); kinds(th.Items) != "person" {
		t.Errorf("items = %q", kinds(th.Items))
	}
}

func TestTheDoneKeptReplyBoxNamesTheAgent(t *testing.T) {
	v := runView{Facts: factsView{Harness: "claude"}}
	if got := messageOf(taskIn("7", domain.Done), v).Placeholder; got != "Reply to claude to start it again" {
		t.Errorf("placeholder = %q", got)
	}
}

func personRow(s *script, after time.Duration, source, by, text string) {
	s.add(after, domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: domain.Person(by), Text: text, Source: source})
}

func authors(th thread) string {
	var out []string
	for _, it := range th.Items {
		out = append(out, it.By+":"+strings.Join(it.Paras, "/"))
	}
	return strings.Join(out, " | ")
}

func TestATypedLineAndTheLogsCopyOfItAreOneLineWithTheTypedAuthor(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTyped, "Mia", "Also check .nvmrc")
	personRow(s, sec(2), domain.SourceTranscript, "", "Also check .nvmrc ")
	// The log may tell its copy before the typed row is kept.
	personRow(s, sec(3), domain.SourceTranscript, "", "Second line")
	personRow(s, sec(4), domain.SourceTyped, "Mia", "Second line")
	th := threadOf(nil, s.rows, nil)
	if got, want := authors(th), "Mia:Also check .nvmrc | Mia:Second line"; got != want {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestALineOnlyTheLogTellsWasTypedInTheTerminalAndAnUnpairedTypedLineStillShows(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", "typed in the terminal")
	personRow(s, sec(2), domain.SourceTyped, "Mia", "sent from the page")
	th := threadOf(nil, s.rows, nil)
	if got, want := authors(th), "In the terminal:typed in the terminal | Mia:sent from the page"; got != want {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestTheLogsCopyOfThePromptIsNotShownAgain(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", "Do it   now")
	personRow(s, sec(2), domain.SourceTranscript, "", "Do it now")
	th := threadOf(&promptLine{Text: "Do it now", By: "Mia", At: start}, s.rows, nil)
	if got, want := authors(th), "Mia:Do it now | In the terminal:Do it now"; got != want {
		t.Errorf("lines = %q, want %q (the prompt once, a later same line shown)", got, want)
	}
}

func TestWhatMoorTypesItselfIsNotAPersonsLine(t *testing.T) {
	s := new(script)
	for _, text := range []string{
		domain.AnswerPrefix(3) + " Set it to 22",
		"Applied: the repository spec is now v2.",
		"Dropped: a person dropped your proposal, so the repository spec stays as it was and nothing changed.",
		"Not applied: the repository spec moved on to v3 first, so nothing changed.",
		"[desk] The session restarted. The task's prompt is in /share/prompt.md.",
		"Your task is in /share/prompt.md. Read it and do what it says.",
	} {
		personRow(s, sec(1), domain.SourceTranscript, "", text)
	}
	if th := threadOf(nil, s.rows, nil); len(th.Items) != 0 {
		t.Errorf("items = %s, want none", authors(th))
	}
}
