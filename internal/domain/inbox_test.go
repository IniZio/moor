package domain

import (
	"slices"
	"testing"
	"time"
)

var inboxAt = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

func inboxIDs(items []InboxItem) string {
	var out string
	for _, it := range items {
		out += string(it.Task.ID)
		if it.Ask != nil {
			out += "/" + string(rune('0'+it.Ask.ID))
		}
		out += " "
	}
	return out
}

func TestTheInboxHoldsOneItemPerAskToMeAndMyEndedTasksNewestFirst(t *testing.T) {
	mine, watched, other := askTask("", "Mia"), askTask("pr-evidence", "Ana"), askTask("", "Ana")
	mine.ID, watched.ID, other.ID = "1", "2", "3"
	ended := askTask("", "Mia")
	ended.ID, ended.State, ended.EndedAt = "4", Done, inboxAt.Add(-time.Hour)
	opened := ended
	opened.ID = "5"
	aud := audience(map[Person]Levels{"Mia": {SpecScope("pr-evidence"): WatchAll}}, nil)
	in := InboxInput{
		Me: "Mia", Tasks: []Task{mine, watched, other, ended, opened}, Aud: aud, Since: inboxAt.Add(-24 * time.Hour),
		Asks: []Ask{
			{ID: 1, Task: "1", Kind: AskQuestion, Text: "Hello or howdy? Both fit.", Created: inboxAt},
			{ID: 2, Task: "1", Kind: AskQuestion, Text: "And the footer?", Created: inboxAt.Add(2 * time.Minute)},
			{ID: 3, Task: "2", Kind: AskQuestion, Text: "Bump CI?", Created: inboxAt.Add(time.Minute)},
			{ID: 4, Task: "1", Kind: AskQuestion, Text: "Answered?", Created: inboxAt, Answered: true, By: "Ken", AnsweredAt: inboxAt},
		},
		Seen: map[TaskID]time.Time{"5": inboxAt},
	}
	got := InboxOf(in)
	if want := "1/2 2/3 1/1 4 "; inboxIDs(got.Waiting) != want {
		t.Fatalf("waiting = %q, want %q", inboxIDs(got.Waiting), want)
	}
	if w := got.Waiting; w[0].Kind != InboxQuestion || w[3].Kind != InboxDone || w[3].Why != "You started this task" || w[1].Why != "You watch pr-evidence" {
		t.Fatalf("kinds and reasons = %v %v %v %v", w[0].Kind, w[1].Why, w[3].Kind, w[3].Why)
	}
	if want := "5 "; inboxIDs(got.Done) != want || !got.Done[0].Done() {
		t.Fatalf("done = %q, want %q", inboxIDs(got.Done), want)
	}
}

func TestANamedPersonLearnsTheAgentNamedThem(t *testing.T) {
	got := InboxOf(InboxInput{
		Me: "Ken", Tasks: []Task{askTask("", "Ana")}, Aud: audience(nil, nil, "Ken"),
		Asks: []Ask{{ID: 1, Task: "7", Kind: AskQuestion, Created: inboxAt}},
	}).Waiting
	if len(got) != 1 || got[0].Why != "The agent named you" {
		t.Fatalf("reasons = %d items", len(got))
	}
}

func TestAWatchedAskSaysWhoIsWatching(t *testing.T) {
	spec, plain := askTask("pr-evidence", "Ana"), askTask("", "Ana")
	plain.ID = "8"
	repo := RepoScope(plain.Repo)
	aud := audience(map[Person]Levels{"Ken": {SpecScope("pr-evidence"): WatchAll, repo: WatchAll}}, nil)
	got := InboxOf(InboxInput{
		Me: "Ken", Tasks: []Task{spec, plain}, Aud: aud,
		Asks: []Ask{{ID: 1, Task: "7", Kind: AskQuestion, Created: inboxAt}, {ID: 2, Task: "8", Kind: AskQuestion, Created: inboxAt.Add(time.Second)}},
	}).Waiting
	if len(got) != 2 || got[0].Why != "You watch example-org/shop-web" || got[1].Why != "You watch pr-evidence" {
		t.Fatalf("reasons = %+v", got)
	}
}

func TestThePullRequestAuthorSeesTheEndOfAnEventTask(t *testing.T) {
	task := askTask("pr-evidence", EventPerson("github"))
	task.State, task.EndedAt = Failed, inboxAt
	aud := audience(nil, nil)
	aud.Author = func(Task) Person { return "github.com/42" }
	inbox := func(me Person) []InboxItem {
		return InboxOf(InboxInput{Me: me, Tasks: []Task{task}, Aud: aud, Seen: map[TaskID]time.Time{}}).Waiting
	}
	if got := inbox("github.com/42"); len(got) != 1 || got[0].Kind != InboxFailed || got[0].Why != "You wrote its pull request" {
		t.Fatalf("the author's inbox = %+v, want the ended task", got)
	}
	if got := inbox("github.com/7"); len(got) != 0 {
		t.Fatalf("an unrelated person's inbox = %+v, want none", got)
	}
	ask := Ask{ID: 1, Task: task.ID, Kind: AskQuestion, Text: "Ship it?", Created: inboxAt}
	if d := aud.AskTo(task, ask); reachLine(d) != "github.com/42:wrote its pull request" {
		t.Fatalf("ask reaches %q", reachLine(d))
	}
}

func TestAHomeChangeStaysUntilTheTaskIsOpenedAfterIt(t *testing.T) {
	task := askTask("", "Mia")
	in := InboxInput{
		Me: "Mia", Tasks: []Task{task}, Aud: audience(nil, nil), Seen: map[TaskID]time.Time{},
		Asks: []Ask{{ID: 1, Task: "7", Kind: AskPropose, Branch: "ask-7", Created: inboxAt}},
	}
	if got := InboxOf(in).Waiting; len(got) != 1 || got[0].Kind != InboxProposal {
		t.Fatalf("before opening: %d items", len(got))
	}
	in.Seen["7"] = inboxAt.Add(time.Second)
	if got := InboxOf(in).Waiting; len(got) != 0 {
		t.Fatalf("after opening: %d items", len(got))
	}
}

func TestDoneKeepsWhatIAnsweredOrDecidedWithinTheWindow(t *testing.T) {
	task := askTask("", "Mia")
	spec := &SpecChange{Base: 3, Text: "a: b"}
	in := InboxInput{
		Me: "Mia", Tasks: []Task{task}, Aud: audience(nil, nil), Since: inboxAt, Now: inboxAt.Add(time.Hour),
		Asks: []Ask{
			{ID: 1, Task: "7", Kind: AskQuestion, Created: inboxAt, Answered: true, Answer: "Shop Pro", By: "Mia", AnsweredAt: inboxAt.Add(time.Minute)},
			{ID: 2, Task: "7", Kind: AskPropose, Spec: spec, Created: inboxAt, Answered: true, Answer: ApplyAnswer, By: "Mia", AnsweredAt: inboxAt.Add(2 * time.Minute)},
			{ID: 3, Task: "7", Kind: AskQuestion, Created: inboxAt, Answered: true, Answer: "x", By: "Ken", AnsweredAt: inboxAt.Add(time.Minute)},
			{ID: 4, Task: "7", Kind: AskPropose, Spec: spec, Created: inboxAt, Answered: true, Answer: StaleAnswer, By: "Mia", AnsweredAt: inboxAt.Add(time.Minute)},
			{ID: 5, Task: "7", Kind: AskQuestion, Created: inboxAt.Add(-48 * time.Hour), Answered: true, Answer: "old", By: "Mia", AnsweredAt: inboxAt.Add(-47 * time.Hour)},
		},
	}
	got := InboxOf(in)
	if want := "7/2 7/1 "; inboxIDs(got.Done) != want || len(got.Waiting) != 0 {
		t.Fatalf("done = %q waiting = %+v, want %q and nothing waiting", inboxIDs(got.Done), got.Waiting, want)
	}
	if got.Done[0].Kind != InboxProposal || got.Done[1].Kind != InboxQuestion {
		t.Fatalf("kinds = %+v", got.Done)
	}
}

func TestAnExpiredSpecProposalLeavesTheInbox(t *testing.T) {
	task := askTask("", "Mia")
	ask := Ask{ID: 1, Task: "7", Kind: AskPropose, Spec: &SpecChange{Base: 1}, Created: inboxAt, Expires: inboxAt.Add(time.Hour)}
	in := InboxInput{Me: "Mia", Tasks: []Task{task}, Asks: []Ask{ask}, Aud: audience(nil, nil), Now: inboxAt}
	if got := InboxOf(in).Waiting; len(got) != 1 {
		t.Fatalf("before it expires: %+v", got)
	}
	in.Now = inboxAt.Add(2 * time.Hour)
	if got := InboxOf(in).Waiting; len(got) != 0 {
		t.Fatalf("after it expired: %+v", got)
	}
}

func TestNoticesAreTheTasksOfTheWaitingEndsAndNotTheAsks(t *testing.T) {
	ended, failed, asked := askTask("", "Mia"), askTask("", "Mia"), askTask("", "Mia")
	ended.ID, ended.State, ended.EndedAt = "1", Done, inboxAt.Add(-time.Hour)
	failed.ID, failed.State, failed.EndedAt = "2", Failed, inboxAt.Add(-2*time.Hour)
	asked.ID = "3"
	got := InboxOf(InboxInput{
		Me: "Mia", Tasks: []Task{ended, failed, asked}, Aud: audience(nil, nil), Since: inboxAt.Add(-24 * time.Hour),
		Asks: []Ask{{ID: 1, Task: "3", Kind: AskQuestion, Text: "Which?", Created: inboxAt}},
	})
	if len(got.Waiting) != 3 {
		t.Fatalf("waiting = %q, want the question and two ends", inboxIDs(got.Waiting))
	}
	if want := []TaskID{"1", "2"}; !slices.Equal(got.Notices(), want) {
		t.Fatalf("notices = %v, want %v and not the question's task", got.Notices(), want)
	}
}
