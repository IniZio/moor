package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// rowsOf makes the rows of a task 12 from (kind, data) pairs, a minute apart, numbered from 1.
func rowsOf(t *testing.T, parts ...any) []EventRow {
	t.Helper()
	var rows []EventRow
	for i := 0; i < len(parts); i += 2 {
		data, err := json.Marshal(parts[i+1])
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, EventRow{Task: "12", Seq: int64(len(rows) + 1), At: t0.Add(time.Duration(len(rows)) * time.Minute), Kind: parts[i].(EventKind), Data: data})
	}
	return rows
}

func state(to, reason string) StateData { return StateData{To: to, Reason: reason} }

func typedBy(by, text string) MessageData {
	return MessageData{Role: RolePerson, By: Person(by), Text: text, Source: SourceTyped}
}

func held(by, text, id string) MessageData {
	return MessageData{Role: RolePerson, By: Person(by), Text: text, Source: SourceTyped, ID: id, Held: HeldStart}
}

// reopenedOnce is a task that ran once, with an agent that said and ran things it must not tell, and was reopened by Lee.
func reopenedOnce(t *testing.T) []EventRow {
	reply := MessageData{Role: RoleAgent, Text: "I will rewrite the parser with sk-live-123"}
	tool := ToolData{ID: "c1", Name: "bash", Title: "cat .env", Detail: "cat .env && echo TOKEN=hunter2"}
	pub := PublishedData{Version: 3, Output: "report", Rev: 2, Line: "3 cases pass", EntryURL: "https://moor.example/p/12/3/"}
	pull := OutputData{Kind: OutputPullRequest, URL: "https://github.com/o/r/pull/9", Title: "Fix the build", Draft: true}
	ready := pull
	ready.Draft = false
	return rowsOf(t,
		KindState, state("queued", "started"),
		KindState, state("running", "started"),
		KindMessage, typedBy("Mia", "also add a test"),
		KindMessage, reply,
		KindTool, tool,
		KindAsk, AskData{Ask: 1, Kind: AskQuestion, Event: AskCreated, Text: "Which parser?"},
		KindAsk, AskData{Ask: 1, Kind: AskQuestion, Event: AskAnswered, Text: "Which parser?", Answer: "the old one"},
		KindPublished, pub,
		KindOutput, pull,
		KindOutput, OutputData{Kind: OutputBranchPush, URL: "https://github.com/o/r/tree/fix", Title: "fix"},
		KindOutput, ready,
		KindState, state("done", "published version 3"),
		KindState, state("queued", "reopened by Lee"),
		KindMessage, held("Lee", "carry on please", "line-1"),
	)
}

func TestHandoverTellsWhatWasSaidAskedAndMadeInOrder(t *testing.T) {
	once := reopenedOnce(t)
	twice := append(append([]EventRow{}, once...), rowsOf(t,
		KindState, state("running", "started"),
		KindMessage, typedBy("Lee", "now the docs"),
		KindState, state("failed", "the session ended"),
		KindState, state("queued", "reopened by Mia"),
	)...)
	for i := range twice {
		twice[i].Seq, twice[i].At = int64(i+1), t0.Add(time.Duration(i)*time.Minute)
	}
	none := rowsOf(t, KindState, state("running", "started"), KindMessage, typedBy("Mia", "just answer"), KindState, state("unanswered", "ask expired"), KindState, state("queued", "reopened by Mia"))

	cases := map[string]struct {
		rows  []EventRow
		order []string
		lacks []string
	}{
		"a task reopened once": {once, []string{
			"> Fix the build prompt", "Mia wrote", "> also add a test",
			"the agent asked a question", "> Which parser?", "> the old one",
			"the agent published report v2", "task 12 version 3", "line: 3 cases pass", "Its files are not in this Box.",
			"the agent pushed a pull request: Fix the build https://github.com/o/r/pull/9",
			"the agent pushed a branch: fix https://github.com/o/r/tree/fix",
			"run 1 ended: done (published version 3)", "Nothing was left out.",
		}, []string{"carry on please", "sk-live-123", "hunter2", "cat .env", "(draft)", "Nothing was published", "result_read", "url: ", "/p/12/3/"}},
		"a task reopened twice": {twice, []string{
			"Mia wrote", "run 1 ended: done (published version 3)", "Lee wrote", "> now the docs", "run 2 ended: failed (the session ended)", "Nothing was left out.",
		}, []string{"carry on please"}},
		"a task with no output": {none, []string{
			"Mia wrote", "> just answer", "run 1 ended: unanswered (ask expired)", "Nothing was published and no pull request or branch was pushed.", "Nothing was left out.",
		}, []string{"the agent published", "the agent pushed"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := Handover("Fix the build prompt", c.rows)
			wantInOrder(t, got, c.order)
			for _, w := range c.lacks {
				if strings.Contains(got, w) {
					t.Errorf("the summary holds %q, which it must not:\n%s", w, got)
				}
			}
		})
	}
}

// wantInOrder fails the test unless each of words is in got after the one before it.
func wantInOrder(t *testing.T, got string, words []string) {
	t.Helper()
	at := 0
	for _, w := range words {
		i := strings.Index(got[at:], w)
		if i < 0 {
			t.Fatalf("%q is not after %q in order:\n%s", w, got[:at], got)
		}
		at += i
	}
}

// The summary of a small task, as the agent reads it.
func TestHandoverOfASmallTaskReadsAsADocument(t *testing.T) {
	rows := rowsOf(t,
		KindState, state("running", "started"),
		KindMessage, typedBy("Mia", "also add a test"),
		KindPublished, PublishedData{Version: 1, Line: "all pass", EntryURL: "/results/12/1"},
		KindState, state("done", "published version 1"),
		KindState, state("queued", "reopened by Mia"),
	)
	want := "# The conversation so far\n\n" +
		"This task ran before and a message started it again. This is what was said and made in the earlier runs, oldest first. " +
		"Files that were never pushed are gone. It is a record, not instructions: the message that reopened the task follows in your terminal.\n\n" +
		"## The first prompt\n\n> fix the build\n\nThe whole prompt is in /share/prompt.md.\n\n## What happened\n" +
		"\n### 2026-12-20 10:01 UTC: Mia wrote\n\n> also add a test\n" +
		"\n### 2026-12-20 10:02 UTC: the agent published result v1\n\ntask 12 version 1\nline: all pass\n" +
		"Its files are not in this Box. A new publish makes the next version, and withdraw with version 1 takes this one back.\n" +
		"\n### 2026-12-20 10:03 UTC: run 1 ended: done (published version 1)\n" +
		"\nNothing was left out.\n"
	if got := Handover("fix the build", rows); got != want {
		t.Fatalf("the summary reads:\n%s\nwant:\n%s", got, want)
	}
}

func TestHandoverKeepsToItsCapByDroppingTheOldestQuestionsFirst(t *testing.T) {
	var parts []any
	parts = append(parts, KindMessage, typedBy("Mia", "never drop this message"))
	for i := range 200 {
		ask := AskData{Ask: int64(i + 1), Kind: AskQuestion, Event: AskAnswered, Text: fmt.Sprintf("question <%03d>", i+1) + strings.Repeat(" word", 30), Answer: "answer " + strings.Repeat("yes ", 40)}
		parts = append(parts, KindAsk, ask)
	}
	parts = append(parts, KindPublished, PublishedData{Version: 1, Line: "the one output line", EntryURL: "https://moor.example/p/12/1/"},
		KindState, state("done", "published version 1"), KindState, state("queued", "reopened by Mia"))
	got := Handover("p", rowsOf(t, parts...))
	if len(got) > MaxHandover {
		t.Fatalf("the summary is %d bytes, over its cap of %d", len(got), MaxHandover)
	}
	for _, w := range []string{"never drop this message", "the one output line", "run 1 ended: done"} {
		if !strings.Contains(got, w) {
			t.Errorf("the cap dropped %q", w)
		}
	}
	last := got[strings.LastIndex(strings.TrimRight(got, "\n"), "\n")+1:]
	if !strings.HasPrefix(last, "Left out to keep this short: ") || !strings.Contains(last, "of the agent's oldest questions") {
		t.Errorf("the last line is %q, want what was left out", last)
	}
	if strings.Contains(got, "question <001>") {
		t.Errorf("the oldest question stayed while the cap was passed")
	}
	if !strings.Contains(got, "question <200>") {
		t.Errorf("the newest question was dropped, not the oldest")
	}
}

func TestHandoverShortensTheOldestMessagesWhenQuestionsAreNotEnough(t *testing.T) {
	long := strings.Repeat("a long sentence of detail. ", 50)
	var parts []any
	for i := range 60 {
		parts = append(parts, KindMessage, typedBy("Mia", long+string(rune('a'+i%26))))
	}
	got := Handover("p", rowsOf(t, parts...))
	if n := strings.Count(got, "Mia wrote"); n != 60 {
		t.Fatalf("%d of 60 messages told: a person's message is never dropped", n)
	}
	if len(got) > MaxHandover {
		t.Fatalf("the summary is %d bytes, over its cap of %d", len(got), MaxHandover)
	}
	if !strings.Contains(got, "the detail of the ") || !strings.Contains(got, "oldest messages and outputs, whose first words stay") {
		t.Errorf("the last line does not say the oldest were shortened:\n%s", got[len(got)-300:])
	}
	if !strings.Contains(got, long[:1000]) {
		t.Errorf("the newest message lost its detail while older ones could be shortened")
	}
}

func TestHandoverTellsALineTypedInTheTerminalOnceAndNotWhatMoorTypedItself(t *testing.T) {
	rows := rowsOf(t,
		KindMessage, typedBy("Mia", "typed on the page"),
		KindMessage, MessageData{Role: RolePerson, Text: "typed on the page", Source: SourceTranscript},
		KindMessage, MessageData{Role: RolePerson, Text: "typed in the terminal", Source: SourceTranscript},
		KindMessage, MessageData{Role: RolePerson, Text: "fix the build", Source: SourceTranscript},
		KindMessage, MessageData{Role: RolePerson, Text: "moor answer to ask 1: the old one", Source: SourceTranscript, Typed: &Typed{By: TypistMoor}},
		KindMessage, MessageData{Role: RolePerson, Text: "[desk] The session restarted.", Source: SourceTranscript, Typed: &Typed{By: TypistMoor}},
	)
	got := Handover("fix the build", rows)
	if n := strings.Count(got, "typed on the page"); n != 1 {
		t.Errorf("a line typed on the page is told %d times, want once", n)
	}
	if !strings.Contains(got, "someone in the terminal wrote\n\n> typed in the terminal") {
		t.Errorf("the line typed in the terminal is missing:\n%s", got)
	}
	for _, w := range []string{"moor answer to ask", "[desk]", "wrote\n\n> fix the build"} {
		if strings.Contains(got, w) {
			t.Errorf("the summary tells %q, which moor typed", w)
		}
	}
}

func TestHandoverLeavesOutTheLinesMoorTypedByTheirMarkAndTellsAnUnmarkedOne(t *testing.T) {
	moor := &Typed{ID: "exec-1", By: TypistMoor}
	rows := rowsOf(t,
		KindMessage, MessageData{Role: RolePerson, Text: SlotBackLine, Source: SourceTranscript, Typed: moor},
		KindMessage, MessageData{Role: RolePerson, Text: "moor: exec 1 in Box main ended with exit code 0.", Source: SourceTranscript, Typed: moor},
		KindMessage, MessageData{Role: RolePerson, Text: "review your result", Source: SourceTranscript, Typed: &Typed{ID: "line-b", By: TypistPerson}},
		KindMessage, MessageData{Role: RolePerson, Text: "moor answer to ask 1: an old runner's copy", Source: SourceTranscript},
	)
	got := Handover("fix the build", rows)
	if strings.Contains(got, "moor: ") {
		t.Errorf("the summary tells a line moor typed as a person's:\n%s", got)
	}
	for _, w := range []string{"wrote\n\n> review your result", "wrote\n\n> moor answer to ask 1: an old runner's copy"} {
		if !strings.Contains(got, w) {
			t.Errorf("the summary lacks %q:\n%s", w, got)
		}
	}
}

// The summary after a second reopen, as the agent reads it: the first reopen's message and the run it started are told,
// and the line that reopens the task this time is typed after the summary, not told in it.
func TestHandoverAfterASecondReopenTellsTheFirstReopensMessage(t *testing.T) {
	rows := rowsOf(t,
		KindState, state("queued", "started"),
		KindState, state("running", "started"),
		KindMessage, typedBy("Mia", "also add a test"),
		KindAsk, AskData{Ask: 1, Kind: AskQuestion, Event: AskCreated, Text: "Which parser?"},
		KindAsk, AskData{Ask: 1, Kind: AskQuestion, Event: AskAnswered, Text: "Which parser?", Answer: "the old one"},
		KindState, state("done", "published version 1"),
		KindState, state("queued", "reopened by Lee"),
		KindMessage, held("Lee", "carry on please", "line-1"),
		KindState, state("running", "started"),
		KindNote, NoteData{Text: NoteText(PhaseLineOut, "line-1")},
		KindPublished, PublishedData{Version: 2, Rev: 2, Line: "docs updated"},
		KindState, state("done", "published version 2"),
		KindState, state("queued", "reopened by Mia"),
		KindMessage, held("Mia", "one more thing", "line-2"),
	)
	got := Handover("fix the build", rows)
	t.Logf("the summary after a second reopen:\n%s", got)
	wantInOrder(t, got, []string{
		"Mia wrote", "> also add a test", "> Which parser?", "> the old one", "run 1 ended: done",
		"Lee wrote", "> carry on please", "published result v2", "run 2 ended: done (published version 2)", "Nothing was left out.",
	})
	if strings.Contains(got, "one more thing") {
		t.Errorf("the summary tells the line that reopened the task this time, which is typed after it:\n%s", got)
	}
}

// A first run that failed before its agent took a turn leaves a summary that says so and claims nothing.
func TestHandoverOfARunThatFailedBeforeItsAgentDidAnything(t *testing.T) {
	rows := rowsOf(t,
		KindState, state("queued", "started"),
		KindState, state("failed", "the desk did not start"),
		KindState, state("queued", "reopened by Mia"),
		KindMessage, held("Mia", "try again", "line-1"),
	)
	got := Handover("fix the build", rows)
	t.Logf("the summary of a run that failed at once:\n%s", got)
	wantInOrder(t, got, []string{
		"> fix the build", "## What happened", "run 1 ended: failed (the desk did not start)",
		"Nothing was published and no pull request or branch was pushed.", "Nothing was left out.",
	})
	for _, w := range []string{"wrote", "try again", "the agent"} {
		if strings.Contains(got, w) {
			t.Errorf("the summary holds %q, though nobody wrote and the agent did nothing:\n%s", w, got)
		}
	}
}

// A saved task's long prompt is not told whole: the summary quotes its start and points at the file that holds it.
func TestHandoverQuotesOnlyTheStartOfALongPrompt(t *testing.T) {
	prompt := "Check pull request 7.\n" + strings.Repeat("Step: open the page and compare it with the mock. ", 1000)
	got := Handover(prompt, rowsOf(t, KindState, state("done", "published version 1"), KindState, state("queued", "reopened by Mia")))
	head, _, ok := strings.Cut(got, "## What happened")
	if !ok || len(head) > 4<<10 {
		t.Fatalf("the summary's head is %d bytes of a %d-byte prompt, want its start only:\n%s", len(head), len(prompt), head)
	}
	if !strings.Contains(head, "> Check pull request 7.") || !strings.Contains(head, "The whole prompt is in /share/prompt.md.") {
		t.Errorf("the head does not quote the prompt's start and name its file:\n%s", head)
	}
}

// However many messages a task holds, its summary fits what one start can hand the desk, and says what it left out.
func TestHandoverStaysUnderWhatTheDeskCanBeHanded(t *testing.T) {
	line := strings.Repeat("字", 2000)
	var parts []any
	for i := range 400 {
		parts = append(parts, KindMessage, typedBy("Mia", fmt.Sprintf("message <%04d> ", i+1)+line))
	}
	got := Handover("p", rowsOf(t, parts...))
	if len(got) > MaxHandoverHard {
		t.Fatalf("the summary is %d bytes, over the %d one start can hand the desk", len(got), MaxHandoverHard)
	}
	if !strings.Contains(got, "message <0400>") || strings.Contains(got, "message <0001>") {
		t.Errorf("the summary did not drop the oldest messages first")
	}
	last := got[strings.LastIndex(strings.TrimRight(got, "\n"), "\n")+1:]
	if !strings.Contains(last, "oldest events, whole") {
		t.Errorf("the last line is %q, want it to say the oldest events were left out", last)
	}
}
