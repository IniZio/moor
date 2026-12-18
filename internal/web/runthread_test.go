package web

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func tool(s *script, id, name, title, status string) {
	s.add(min2(1, 0), domain.KindTool, domain.ToolData{ID: id, Name: name, Title: title, Status: status})
}

func TestEachToolCallIsOneItemInOrderWithItsTitleAndTheCallInFull(t *testing.T) {
	s := new(script)
	for i, n := range []string{"Bash", "Bash", "Read"} {
		tool(s, string(rune('a'+i)), n, n+" call", domain.ToolCompleted)
	}
	s.add(sec(2), domain.KindTool, domain.ToolData{ID: "d", Name: "Bash", Title: "Ran npm test | tail…", Detail: "npm test | tail -n 20", Status: domain.ToolCompleted})
	th := threadOf(nil, s.rows, nil, "")
	if got := kinds(th.Items); got != "tool tool tool tool" {
		t.Fatalf("items = %q, want one item for each call", got)
	}
	last := th.Items[3]
	if last.Line != "Ran npm test | tail…" || last.Detail != "npm test | tail -n 20" {
		t.Errorf("the call is %q holding %q, want its title and the whole command", last.Line, last.Detail)
	}
	if th.Items[2].Line != "Read call" || th.Items[2].Detail != "Read call" {
		t.Errorf("a call with no detail is %+v, want its title as its detail", th.Items[2])
	}
}

func TestAMessageSitsBetweenCallsAndAFailedCallIsMarkedAndItsFoldIsNot(t *testing.T) {
	s := new(script)
	tool(s, "a", "Bash", "npm test", domain.ToolFailed)
	s.add(sec(5), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Tests fail."})
	tool(s, "b", "Edit", "Edited .nvmrc", domain.ToolCompleted)
	s.note(sec(9), domain.PhaseTurn, "1")
	s.add(sec(12), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Done."})
	th := threadOf(nil, s.rows, nil, "")
	if got := kinds(th.Items); got != "fold agent agent" {
		t.Fatalf("items = %q", got)
	}
	fold := th.Items[0]
	if kinds(fold.Nested) != "tool tool" || fold.Nested[0].Status != "failed" || fold.Nested[1].Status != "" || fold.Status != "" {
		t.Errorf("fold = %+v, want the failed call marked and the fold plain", fold)
	}
}

func TestACallThatMovesOnTakesItsPlaceAndRunsThenFails(t *testing.T) {
	s := new(script)
	tool(s, "a", "Bash", "one", domain.ToolCompleted)
	tool(s, "b", "Bash", "two", domain.ToolPending)
	if th := threadOf(nil, s.rows, nil, ""); len(th.Items) != 2 || th.Items[1].Status != "running" {
		t.Errorf("running = %+v", th.Items)
	}
	tool(s, "b", "Bash", "two", domain.ToolFailed)
	if th := threadOf(nil, s.rows, nil, ""); len(th.Items) != 2 || th.Items[1].Status != "failed" || th.Items[0].Status != "" {
		t.Errorf("failed = %+v", th.Items)
	}
}

func TestAnAgentLineReadTwiceIsOneLineAndThePlanCountsItsDoneSteps(t *testing.T) {
	s := new(script)
	s.add(0, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "first", ID: "x"})
	s.add(1, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "first", ID: "x"})
	s.add(2, domain.KindPlan, domain.PlanData{Entries: []domain.PlanEntry{{Text: "a", Status: "completed"}, {Text: "b", Status: "completed"}, {Text: "c", Status: "in_progress"}, {Text: "d", Status: "pending"}}})
	th := threadOf(nil, s.rows, nil, "")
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
	th := threadOf(nil, s.rows, nil, "")
	if len(th.Items) != 2 || th.Items[1].Kind != itemAsk || th.Items[1].AskID != "4" {
		t.Errorf("items = %+v", th.Items)
	}
	v := runView{Thread: th, Asks: []askView{{ID: "4"}, {ID: "9"}}}
	if got := v.unplacedAsks(); len(got) != 1 || got[0] != 1 {
		t.Errorf("unplaced = %v, want the second ask", got)
	}
}

func TestASavedTasksSourceLineSaysHowItStarted(t *testing.T) {
	spec := &domain.Spec{Name: "Dependency check", File: "tasks/deps.yaml"}
	for _, c := range []struct {
		name string
		task domain.Task
		text *domain.EventText
		want string
	}{
		{"a hand run, no reader", domain.Task{Prompt: "Go", Spec: spec, StartedBy: "Mia", Event: &domain.Event{Source: "run", Group: "seed-7"}}, nil, "Dependency check · run by Mia"},
		{"a hand run, a reader with no words", domain.Task{Prompt: "Go", Spec: spec, StartedBy: "Mia", Event: &domain.Event{Source: "portal", Group: "g"}}, &domain.EventText{}, "Dependency check · run by Mia"},
		{"a schedule", domain.Task{Prompt: "Go", Spec: spec, StartedBy: domain.EventStarterPrefix + "portal", Event: &domain.Event{Source: "portal", Group: "g"}}, &domain.EventText{Subject: "schedule, daily 09:30", Starter: "a schedule"}, "Dependency check · schedule, daily 09:30"},
		{"a pull request", domain.Task{Prompt: "Go", Spec: spec, StartedBy: domain.EventStarterPrefix + "github", Event: &domain.Event{Source: "github", Group: "pr-9"}}, &domain.EventText{Subject: "Pull request #9", Verb: "opened", Actor: "Ken"}, "Dependency check · Pull request #9 opened by Ken"},
	} {
		task := taskIn("7", domain.Done)
		task.Prompt, task.Spec, task.StartedBy, task.Event = c.task.Prompt, c.task.Spec, c.task.StartedBy, c.task.Event
		deps := Deps{Now: func() time.Time { return start }}
		if c.text != nil {
			deps.Events = domain.EventReaders{c.task.Event.Source: fixedReader{*c.text}}
		}
		s := &server{deps: deps}
		v := s.run(context.Background(), task, (&script{id: "7"}).setUp().rows)
		if len(v.Thread.Items) == 0 || v.Thread.Items[0].Kind != itemSource || v.Thread.Items[0].Line != c.want {
			t.Errorf("%s: items %+v, want the source line %q", c.name, v.Thread.Items, c.want)
		}
	}
}

func TestTheStatusLineCountsOpenQuestionsAndNamesWhoWasAsked(t *testing.T) {
	open := func(toMe bool, to ...string) askView { return askView{State: askOpen, ToMe: toMe, ToNames: to} }
	for _, c := range []struct {
		name string
		asks []askView
		want string
	}{
		{"one to me", []askView{open(true, "Mia")}, "claude is waiting for your answer · 3m"},
		{"none listed", nil, "claude is waiting for your answer · 3m"},
		{"one to others", []askView{open(false, "Mia")}, "claude is waiting for Mia's answer · 3m"},
		{"one to several", []askView{open(false, "Mia", "Ken")}, "claude is waiting for Mia and Ken's answer · 3m"},
		{"two open", []askView{open(false, "Mia"), open(true, "Ken")}, "claude is waiting for 2 answers · 3m"},
		{"one open, one answered", []askView{open(true), {State: askAnswered}}, "claude is waiting for your answer · 3m"},
	} {
		v := runView{Live: true, Asking: true, Asks: c.asks, Facts: factsView{Harness: "claude", Dur: "3m"}}
		if got := v.statusLine(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTheStatusLineSaysWhatTheTaskDoes(t *testing.T) {
	v := runView{Live: true, Facts: factsView{Harness: "claude", Dur: "3m"}}
	if got := v.statusLine(); got != "claude is working · 3m" {
		t.Errorf("working = %q", got)
	}
	v = runView{Row: rowView{Group: domain.GroupDone}, Facts: factsView{Dur: "6m"}, BoxLine: "Its Box is kept until 19 Dec 07:54."}
	if got := v.statusLine(); got != "Worked for 6m. Its Box is kept until 19 Dec 07:54." {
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
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person fold agent" {
		t.Fatalf("items = %q", got)
	}
	fold := th.Items[1]
	if fold.Line != "Worked for 4m 00s · 2 steps" || kinds(fold.Nested) != "agent tool tool" {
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
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person fold agent tool" {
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
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person agent person agent" {
		t.Errorf("items = %q, want two turns of no work to fold", got)
	}
}

func TestATurnWithNoWorkOfTheAgentsHasNoFold(t *testing.T) {
	s := new(script)
	s.note(sec(20), domain.PhaseTurn, "20s")
	if th := threadOf(&promptLine{Text: "Ask", At: start}, s.rows, nil, ""); kinds(th.Items) != "person" {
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
	th := threadOf(nil, s.rows, nil, "")
	if got, want := authors(th), "Mia:Also check .nvmrc | Mia:Second line"; got != want {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestALineOnlyTheLogTellsWasTypedInTheTerminalAndAnUnpairedTypedLineStillShows(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", "typed in the terminal")
	personRow(s, sec(2), domain.SourceTyped, "Mia", "sent from the page")
	th := threadOf(nil, s.rows, nil, "")
	if got, want := authors(th), "In the terminal:typed in the terminal | Mia:sent from the page"; got != want {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestTheLogsCopyOfThePromptIsNotShownAgain(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", "Do it   now")
	personRow(s, sec(2), domain.SourceTranscript, "", "Do it now")
	th := threadOf(&promptLine{Text: "Do it now", By: "Mia", At: start}, s.rows, nil, "")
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
	if th := threadOf(nil, s.rows, nil, ""); len(th.Items) != 0 {
		t.Errorf("items = %s, want none", authors(th))
	}
}

func TestABareAddressInAgentTextIsALinkAndAListIsAList(t *testing.T) {
	got := agentHTML("See http://10.0.0.1:8080/results/1/2 now.\n\n- one\n- two\n\n1. first\n2. second")
	for _, want := range []string{`<a href="http://10.0.0.1:8080/results/1/2"`, `rel="noopener noreferrer"`, "<ul>", "<li>one</li>", "<ol>", "<li>first</li>"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(agentHTML("a\n\n---\n\nb"), "<hr") {
		t.Error("a horizontal rule is drawn")
	}
	if html := renderOf(t, messageRow(threadItem{Kind: itemAgent, HTML: got})); !strings.Contains(html, "data-prose") || strings.Contains(renderOf(t, messageRow(threadItem{Kind: itemPerson, Paras: []string{"x"}})), "data-prose") {
		t.Errorf("only a message drawn from markdown carries data-prose: %s", html)
	}
}

func TestAnAgentMessageIsDrawnFromMarkdownWithNoRawHTML(t *testing.T) {
	s := new(script)
	said(s, sec(1), "Fixed `sum.js` and **it works**.\n\n- one\n- two\n\n<script>alert(1)</script>\n\n[docs](https://example.com) and [bad](javascript:alert(1))\n\n```\nnpm test\n```")
	got := threadOf(nil, s.rows, nil, "").Items[0].HTML
	for _, want := range []string{"<code>sum.js</code>", "<strong>it works</strong>", "<li>one</li>", "<li>two</li>", "<pre><code>npm test", `rel="noopener noreferrer"`, `href="https://example.com"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the message lacks %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"<script", "javascript:"} {
		if strings.Contains(got, bad) {
			t.Errorf("the message keeps %q:\n%s", bad, got)
		}
	}
}

func TestAPersonsTextStaysPlainWithItsLineBreaks(t *testing.T) {
	v := runView{Thread: thread{Items: []threadItem{{Kind: itemPerson, Paras: []string{"a **b**\nsecond <i>line</i>"}}}}}
	html := drawBody(t, v, "agent")
	if flat := strings.Join(strings.Fields(html), " "); !strings.Contains(flat, "a **b**<br> second &lt;i&gt;line&lt;/i&gt;") {
		t.Errorf("the person's text is not plain with its break:\n%s", html)
	}
}

func TestTheReviewPromptMoorTypesIsNotAPersonsLine(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", "Check your page before it is accepted:\n  does it show the output?")
	th := threadOf(&promptLine{Text: "Do it", At: start, Review: "Check your page before it is accepted: does it show the output?"}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person source" {
		t.Fatalf("items = %q, want the prompt, then the review as a folded line", got)
	}
	if r := th.Items[1]; r.Line != "Review by moor" || r.Glyph != "history" || r.Paras[0] != "Check your page before it is accepted: does it show the output?" {
		t.Errorf("review line = %+v, want it to open to the review prompt", r)
	}
}

func TestAPersonsLineShowsAnAuthorOnlyWhenSomeoneElseTypedIt(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), "", "Mia", "mine")
	personRow(s, sec(2), "", "Ana", "hers")
	th := threadOf(nil, s.rows, personNames{}, "Mia")
	if th.Items[0].By != "" || th.Items[1].By != "Ana" {
		t.Errorf("authors = %q and %q, want none for the viewer's own line and Ana for the other", th.Items[0].By, th.Items[1].By)
	}
	if got := threadFor(domain.Task{Prompt: "Hi", StartedBy: "Mia"}, nil, "Mia", personNames{}, "Mia").Items[0].By; got != "" {
		t.Errorf("the viewer's own prompt names %q", got)
	}
}

func TestALineTheLogTellsLateGoesToTheTurnItsSourceTimeFallsIn(t *testing.T) {
	s := new(script)
	said(s, sec(10), "Working.")
	s.note(sec(60), domain.PhaseTurn, "1")
	s.add(sec(70), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Summary of turn one.", At: start.Add(sec(58))})
	s.add(sec(72), domain.KindTool, domain.ToolData{ID: "z", Name: "Bash", Title: "late call", Status: domain.ToolCompleted, Started: start.Add(sec(55))})
	s.add(sec(80), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Turn two.", At: start.Add(sec(75))})
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person fold agent agent" {
		t.Fatalf("items = %q", got)
	}
	if th.Items[2].Paras[0] != "Summary of turn one." || th.Items[3].Paras[0] != "Turn two." {
		t.Errorf("the turns are %v and %v", th.Items[2].Paras, th.Items[3].Paras)
	}
	if !strings.Contains(th.Items[1].Line, "1 step") {
		t.Errorf("fold = %q, want the late call counted in turn one", th.Items[1].Line)
	}
}

func TestMoorsOwnToolsHavePlainTitlesAndOthersKeepTheirs(t *testing.T) {
	for name, want := range map[string]string{
		"mcp__moor__refused": "Checked refused requests", "mcp__moor__publish": "Published a result page", "mcp__moor__ask": "Asked a person",
		"mcp__moor__box_exec": "Ran in the Box", "mcp__moor__box_wait": "Ran in the Box", "ToolSearch": "Looked up tools",
		"mcp__moor__unheard_of": "moor.unheard_of", "Bash": "Ran ls",
	} {
		title := "Ran ls"
		if strings.HasPrefix(name, "mcp__moor__") {
			title = "moor." + strings.TrimPrefix(name, "mcp__moor__")
		}
		if got := plainTitle(domain.ToolData{Name: name, Title: title}); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestTheResultPageIsListedOnceAmongWhatTheTaskMade(t *testing.T) {
	v := runView{
		Row: rowView{ID: "9"}, Result: &resultView{Name: "v2", At: "07:04"},
		Produced: producedView{Items: []producedItem{{Text: "Pull request #12", URL: "https://example.com/pull/12", Kind: "pr"}, {Text: "result page v2", URL: "#result-v2", Kind: "pg"}}},
	}
	var out strings.Builder
	if err := outputRows(v).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.ToLower(out.String()), "result page v2"); n != 1 {
		t.Errorf("the result page is listed %d times:\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), "Pull request #12") {
		t.Error("the pull request is not listed")
	}
}

func TestASavedTasksPromptIsAFoldedSourceLineNotAPersonsMessage(t *testing.T) {
	for _, c := range []struct {
		name  string
		task  domain.Task
		label string
	}{
		{"an event", domain.Task{Prompt: "Check it", StartedBy: domain.EventStarterPrefix + "schedule", Spec: &domain.Spec{Name: "CI Node upgrade"}, Event: &domain.Event{Source: "schedule", Group: "Monday 06:00"}}, "CI Node upgrade · schedule, Monday 06:00"},
		{"a hand run", domain.Task{Prompt: "Check it", Spec: &domain.Spec{Name: "PR evidence"}}, "PR evidence · run by "},
	} {
		th := threadFor(c.task, nil, "", personNames{}, "")
		if len(th.Items) != 1 || th.Items[0].Kind != itemSource || !strings.HasPrefix(th.Items[0].Line, c.label) || th.Items[0].Paras[0] != "Check it" {
			t.Errorf("%s: items %+v, want one source line %q holding the prompt", c.name, th.Items, c.label)
		}
	}
	if th := threadFor(domain.Task{Prompt: "Hi"}, nil, "Mia", personNames{}, ""); th.Items[0].Kind != itemPerson {
		t.Errorf("a typed prompt is %s, want a person's message", th.Items[0].Kind)
	}
}

func renderOf(t *testing.T, c interface {
	Render(context.Context, io.Writer) error
},
) string {
	t.Helper()
	var out strings.Builder
	if err := c.Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAFoldOpensStraightToItsMessagesAndOneActivityPerCallWithTheFullCommand(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Thread: thread{Items: []threadItem{{Kind: itemFold, Line: "Worked for 40s · 2 steps", Nested: []threadItem{
		{Kind: itemAgent, Paras: []string{"Looking."}, HTML: "<p>Looking.</p>"},
		{Kind: itemTool, Name: "Bash", Line: "Ran npm test | tail…", Detail: "npm test | tail -n 20", Status: "failed"},
		{Kind: itemTool, Name: "Read", Line: "Read sum.js", Detail: "Read sum.js"},
	}}}}}
	html := renderOf(t, threadItems(v, v.Thread.Items))
	if n := strings.Count(html, "os-conversation-activity\""); n != 3 {
		t.Errorf("%d activities, want the fold and one for each call:\n%s", n, html)
	}
	for _, want := range []string{"<li>npm test | tail -n 20</li>", `data-status="failed"`, `<span title="Ran npm test | tail…">Ran npm test | tail…</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("the fold lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "commands") || strings.Count(html, "data-status") != 1 {
		t.Errorf("the fold groups calls or marks more than the failed one:\n%s", html)
	}
}

func TestAnotherPersonsLineNamesThemSmallAboveTheBoxAndTheViewersOwnDoesNot(t *testing.T) {
	own := renderOf(t, messageRow(threadItem{Kind: itemPerson, Paras: []string{"mine"}}))
	other := renderOf(t, messageRow(threadItem{Kind: itemPerson, By: "Ana", Paras: []string{"hers"}}))
	if strings.Contains(own, "author") {
		t.Errorf("the viewer's own line names someone: %s", own)
	}
	if !strings.HasPrefix(other, `<small class="os-conversation-author">Ana</small><div class="os-conversation-message"`) {
		t.Errorf("the other line = %s, want the name before the box", other)
	}
}

func TestTheStatusLineIsLedByTheBirdWithNoCheckAndSaysWhenTheBoxIsKept(t *testing.T) {
	v := runView{Row: rowView{ID: "9", Group: domain.GroupDone}, Facts: factsView{Dur: "51s"}, BoxLine: "Its Box is kept until 19 Dec 07:54."}
	html := renderOf(t, conversation(v))
	for _, want := range []string{`data-pose="cheer"`, "--mo-size:32px", "Worked for 51s. Its Box is kept until 19 Dec 07:54."} {
		if !strings.Contains(html, want) {
			t.Errorf("the status lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "status-ok") || strings.Contains(html, "starts again") {
		t.Errorf("the status keeps the check or the old sentence:\n%s", html)
	}
}

func TestTheBarHoldsTheStateTheFactsAndTheActionsAndTheRepositoryIsInTheCrumb(t *testing.T) {
	v := runView{Row: rowView{ID: "9", Repo: "example-org/shop-web", Group: domain.GroupDone}, Facts: factsView{State: "Done", Harness: "claude", Key: "Mia's key", Dur: "51s", By: "Mia", Ago: "1m ago"}}
	v.Actions = actionsView{Rerun: true}
	lead := renderOf(t, runLead(v, false))
	if !strings.Contains(lead, "#9 · claude · Mia&#39;s key · 51s") || strings.Contains(lead, "1m ago") || strings.Contains(lead, "Mia ·") {
		t.Errorf("the facts = %s, want the number, agent, key and time and neither the repository nor who started it", lead)
	}
	if trail := runTrail(v); len(trail) != 2 || trail[1].Label != "shop-web" {
		t.Errorf("the crumb = %+v, want Tasks then shop-web", trail)
	}
	if !strings.Contains(renderOf(t, runEnd(v, true)), `hx-swap-oob="true"`) || strings.Contains(renderOf(t, runEnd(v, false)), "hx-swap-oob") {
		t.Error("a redraw swaps the actions in place and the first page does not")
	}
}

func TestTheStageTabRowHoldsTheResultsTabItsTimeAndTheLinkOutAndTheNarrowSwitchHasChat(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Result: &resultView{Name: "v2", At: "07:54", URL: "https://results.example/9/v2"}}
	tabs := renderOf(t, runTabs(v, partResult))
	for _, want := range []string{">Result page v2</a>", "published 07:54", "Open in a new tab"} {
		if !strings.Contains(tabs, want) {
			t.Errorf("the tab row lacks %q:\n%s", want, tabs)
		}
	}
	if strings.Contains(renderOf(t, resultPane(v)), "published") {
		t.Error("the pane has a second header")
	}
	v.Pane = paneChat
	chat := renderOf(t, runSwitch(v, partResult))
	if !strings.Contains(chat, `aria-current="page" aria-selected="true">Chat`) || strings.Count(chat, "os-tabs-tab") != 5 {
		t.Errorf("the switch = %s, want Chat current among five panes", chat)
	}
	if paneOf("") != paneChat || paneOf(partResult) != paneStage {
		t.Error("an address with no part shows the conversation and one with a part the stage")
	}
}

func TestTheOutputsAreOneLinkEachWithAGlyphAMetaAndAnArrowOutAndTheResultPageOnce(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Result: &resultView{Name: "v2", At: "07:54"}, Produced: producedView{Items: []producedItem{
		{Text: "branch fix-sum", URL: "https://example.com/tree/fix-sum", Kind: "branch", Meta: "pushed 07:53"},
		{Text: "result page v2", URL: "#result-v2", Kind: "pg"},
	}}}
	html := renderOf(t, outputRows(v))
	for _, want := range []string{"git-branch", ">pushed 07:53<", "external-link", ">published 07:54<"} {
		if !strings.Contains(html, want) {
			t.Errorf("the outputs lack %q:\n%s", want, html)
		}
	}
	if n := strings.Count(strings.ToLower(html), "result page v2"); n != 1 {
		t.Errorf("the result page is listed %d times", n)
	}
}
