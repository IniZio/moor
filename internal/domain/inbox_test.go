package domain

import (
	"slices"
	"strconv"
	"strings"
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
	aud := audience(map[Person]Watches{"Mia": {SpecScope("pr-evidence"): true}}, nil)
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

func TestWhatNeedsMeComesBeforeEndedTasksEvenWhenTheEndIsNewer(t *testing.T) {
	asked, done, failed := askTask("", "Mia"), askTask("", "Mia"), askTask("", "Mia")
	asked.ID, done.ID, failed.ID = "1", "2", "3"
	done.State, done.EndedAt = Done, inboxAt.Add(3*time.Hour)
	failed.State, failed.EndedAt = Failed, inboxAt.Add(2*time.Hour)
	got := InboxOf(InboxInput{
		Me: "Mia", Tasks: []Task{done, failed, asked}, Aud: audience(nil, nil), Since: inboxAt.Add(-24 * time.Hour),
		Asks: []Ask{
			{ID: 1, Task: "1", Kind: AskQuestion, Text: "Old?", Created: inboxAt},
			{ID: 2, Task: "1", Kind: AskQuestion, Text: "Older?", Created: inboxAt.Add(-time.Hour)},
		},
	}).Waiting
	if want := "1/1 1/2 2 3 "; inboxIDs(got) != want {
		t.Fatalf("waiting = %q, want %q: asks first, then ends, each newest first", inboxIDs(got), want)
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
	aud := audience(map[Person]Watches{"Ken": {SpecScope("pr-evidence"): true, repo: true}}, nil)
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
	if want := "7/2 7/1 7/4 "; inboxIDs(got.Done) != want || len(got.Waiting) != 0 {
		t.Fatalf("done = %q waiting = %+v, want %q and nothing waiting", inboxIDs(got.Done), got.Waiting, want)
	}
	if got.Done[0].Kind != InboxProposal || got.Done[1].Kind != InboxQuestion {
		t.Fatalf("kinds = %+v", got.Done)
	}
}

func TestAStaleApplyIsListedUnderDone(t *testing.T) {
	task := askTask("", "Mia")
	spec := &SpecChange{Base: 3, Text: "a: b"}
	ask := Ask{ID: 4, Task: "7", Kind: AskPropose, Spec: spec, Created: inboxAt, Answered: true, Answer: StaleAnswer, By: "Mia", AnsweredAt: inboxAt.Add(time.Minute)}
	in := InboxInput{Me: "Mia", Tasks: []Task{task}, Aud: audience(nil, nil), Since: inboxAt, Now: inboxAt.Add(time.Hour), Asks: []Ask{ask}}
	got := InboxOf(in)
	if len(got.Waiting) != 0 || len(got.Done) != 1 || got.Done[0].Kind != InboxProposal || got.Done[0].Ask.Answer != StaleAnswer || !got.Done[0].DoneAt.Equal(ask.AnsweredAt) {
		t.Fatalf("waiting %+v done %+v, want the stale ask alone under Done at the time of its answer", got.Waiting, got.Done)
	}
	in.Asks[0].By = "Ken"
	if got := InboxOf(in); len(got.Done) != 0 {
		t.Errorf("a stale Apply by Ken is under Mia's Done: %+v", got.Done)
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

func refused(id BlockedID, task TaskID, host string, first, last time.Duration) BlockedRequest {
	return BlockedRequest{
		ID: id, Task: task, Proxy: BoxProxy, Host: host, Port: 443, Method: "GET", Path: "/", Entry: "GET /", Reason: DenyHost, Count: 3,
		FirstAt: inboxAt.Add(first), LastAt: inboxAt.Add(last),
	}
}

func TestBlockedRequestsReachTheTasksStarterAndItsWatchers(t *testing.T) {
	task := askTask("pr-evidence", "Mia")
	first := refused(1, "7", "first.example", time.Minute, 3*time.Minute)
	repo := RepoScope(task.Repo)
	aud := audience(map[Person]Watches{"Ken": {repo: true}, "Zed": {SpecScope("pr-evidence"): true}}, nil)
	aud.Author = func(Task) Person { return "Ana" }
	itemOf := func(me Person, in ...BlockedRequest) []InboxItem {
		return InboxOf(InboxInput{Me: me, Tasks: []Task{task}, Blocked: in, Aud: aud, Since: inboxAt.Add(-time.Hour)}).Waiting
	}
	got := itemOf("Mia", first)
	if len(got) != 1 || got[0].Kind != InboxBlocked || got[0].Why != "You started this task" || got[0].Watch != (Watch{}) {
		t.Fatalf("the starter's items = %+v, want one blocked item and no watch", got)
	}
	if ken := itemOf("Ken", first); len(ken) != 1 || ken[0].Why != "You watch example-org/shop-web" || ken[0].Watch.Scope != repo {
		t.Fatalf("the repository's watcher got %+v", ken)
	}
	if zed := itemOf("Zed", first); len(zed) != 1 || zed[0].Why != "You watch pr-evidence" {
		t.Fatalf("the saved task's watcher got %+v", zed)
	}
	if ana := itemOf("Ana", first); len(ana) != 0 {
		t.Fatalf("the pull request's author got %+v, want no blocked item", ana)
	}
	if other := itemOf("Bob", first); len(other) != 0 {
		t.Fatalf("an unrelated person got %+v", other)
	}
}

func hostRows(it InboxItem) string {
	var out []string
	for _, h := range it.Hosts() {
		tasks := map[TaskID]bool{}
		for _, b := range h.Entries {
			tasks[b.Task] = true
		}
		out = append(out, h.Name()+" "+strconv.Itoa(len(tasks)))
	}
	return strings.Join(out, ", ")
}

func TestBlockedRequestsAreOneItemPerRepositoryAndSavedTaskOrFreeTask(t *testing.T) {
	aud := audience(map[Person]Watches{"Mia": {SpecScope("pr-evidence"): true, SpecScope("audit"): true}}, nil)
	var tasks []Task
	var in []BlockedRequest
	hosts := []string{"version.rustfs.com", "osv.example", "pypi.example"}
	for i := range 6 {
		task := askTask("pr-evidence", "Ken")
		task.ID = TaskID(rune('1' + i))
		tasks = append(tasks, task)
		in = append(in, refused(BlockedID(i+1), task.ID, hosts[i%3], time.Duration(i)*time.Minute, time.Duration(i+10)*time.Minute))
	}
	otherRepo, otherSpec, free := askTask("pr-evidence", "Ken"), askTask("audit", "Ken"), askTask("", "Mia")
	otherRepo.ID, otherRepo.Repo.Path, otherSpec.ID, free.ID = "a", "example-org/hanlun-lms", "b", "c"
	tasks = append(tasks, otherRepo, otherSpec, free)
	in = append(in,
		refused(8, "a", "version.rustfs.com", 0, 20*time.Minute),
		refused(9, "b", "version.rustfs.com", 0, time.Minute),
		refused(10, "c", "fonts.example", 0, 30*time.Minute),
		refused(11, "c", "version.rustfs.com", 0, 2*time.Minute),
	)
	got := InboxOf(InboxInput{Me: "Mia", Tasks: tasks, Blocked: in, Aud: aud, Since: inboxAt.Add(-time.Hour)}).Waiting
	var keys []string
	for _, it := range got {
		keys = append(keys, string(it.Task.ID)+" "+string(it.Task.Repo.Path)+": "+hostRows(it))
	}
	want := []string{
		"c example-org/shop-web: fonts.example 1, version.rustfs.com 1",
		"a example-org/hanlun-lms: version.rustfs.com 1",
		"6 example-org/shop-web: pypi.example 2, osv.example 2, version.rustfs.com 2",
		"b example-org/shop-web: version.rustfs.com 1",
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("items = %q, want %q: one per repository and saved task or free task, rows and items newest refusal first", keys, want)
	}
	if six := got[2]; len(six.Tasks) != 6 || six.Tasks[0].ID != "6" || !six.At.Equal(inboxAt.Add(15*time.Minute)) || six.Why != "You watch pr-evidence" {
		t.Fatalf("the saved task's item = tasks %v at %v, why %q; want six, newest first, at the newest refusal", six.Tasks, six.At, six.Why)
	}
}

func TestABlockedItemKeepsOnlyTheHostsARunningTaskWaitsOn(t *testing.T) {
	aud := audience(map[Person]Watches{"Mia": {SpecScope("pr-evidence"): true}}, nil)
	running, ended, endedToo := askTask("pr-evidence", "Ken"), askTask("pr-evidence", "Ken"), askTask("pr-evidence", "Ken")
	running.ID, ended.ID, endedToo.ID = "1", "2", "3"
	ended.State, endedToo.State = Done, Failed
	both := refused(1, "1", "both.example", 0, time.Minute)
	in := []BlockedRequest{both, refused(2, "2", "both.example", 0, 2*time.Minute), refused(3, "2", "gone.example", 0, 3*time.Minute)}
	items := func(tasks ...Task) []InboxItem {
		return InboxOf(InboxInput{Me: "Mia", Tasks: tasks, Blocked: in, Aud: aud, Since: inboxAt.Add(-time.Hour)}).Waiting
	}
	got := items(running, ended, endedToo)
	if len(got) != 1 || hostRows(got[0]) != "both.example 1" || len(got[0].Tasks) != 1 || got[0].Tasks[0].ID != "1" {
		t.Fatalf("items = %q, want one with the host the running task waits on", inboxIDs(got))
	}
	if got := items(ended, endedToo); len(got) != 0 {
		t.Fatalf("with every task ended, items = %q, want none: nothing waits on them", inboxIDs(got))
	}
}

func TestABlockedItemLeavesOnceItsRequestsAreDecidedOrCannotBeAllowed(t *testing.T) {
	task := askTask("", "Mia")
	open := refused(1, "7", "open.example", 0, time.Minute)
	allowed, dismissed, merge, old := open, open, open, open
	allowed.ID, allowed.Decision = 2, AllowedRepo
	dismissed.ID, dismissed.Decision = 3, Dismissed
	merge.ID, merge.Reason, merge.Entry = 4, DenyMerge, ""
	old.ID, old.LastAt = 5, inboxAt.Add(-48*time.Hour)
	count := func(in ...BlockedRequest) int {
		got := InboxOf(InboxInput{Me: "Mia", Tasks: []Task{task}, Blocked: in, Aud: audience(nil, nil), Since: inboxAt.Add(-24 * time.Hour)}).Waiting
		if len(got) == 1 {
			return len(got[0].Blocked)
		}
		return -len(got)
	}
	if n := count(open, allowed, dismissed, merge, old); n != 1 {
		t.Fatalf("the item holds %d requests, want only the open one that may be allowed", n)
	}
	if n := count(allowed, dismissed, merge, old); n != 0 {
		t.Fatalf("with every request decided, refused for good or too old, got %d items, want none", n)
	}
}

func TestNoticesLeaveOutABlockedRequestsItem(t *testing.T) {
	ended, blocked := askTask("", "Mia"), askTask("", "Mia")
	ended.ID, ended.State, ended.EndedAt = "1", Done, inboxAt.Add(-time.Hour)
	blocked.ID = "7"
	got := InboxOf(InboxInput{
		Me: "Mia", Tasks: []Task{ended, blocked}, Aud: audience(nil, nil), Since: inboxAt.Add(-24 * time.Hour),
		Blocked: []BlockedRequest{refused(1, "7", "open.example", 0, time.Minute)},
	})
	if len(got.Waiting) != 2 {
		t.Fatalf("waiting = %q, want the blocked item and the end", inboxIDs(got.Waiting))
	}
	if want := []TaskID{"1"}; !slices.Equal(got.Notices(), want) {
		t.Fatalf("notices = %v, want %v and not the blocked item's task", got.Notices(), want)
	}
}

func TestDoneListsOneRowPerHostADecisionSettledForTheOnesItReached(t *testing.T) {
	saved, sibling, other := askTask("pr-evidence", "Mia"), askTask("pr-evidence", "Mia"), askTask("", "Ana")
	saved.ID, sibling.ID, other.ID = "1", "2", "3"
	decidedAt := inboxAt.Add(-time.Hour)
	req := func(id BlockedID, task TaskID, host string, d Decision, by string, at time.Time) BlockedRequest {
		return BlockedRequest{ID: id, Task: task, Proxy: BoxProxy, Host: host, Port: 443, Entry: "GET /", Decision: d, DecidedBy: by, DecidedAt: at, LastAt: inboxAt.Add(-2 * time.Hour)}
	}
	got := InboxOf(InboxInput{
		Me: "Mia", Tasks: []Task{saved}, DecidedTasks: []Task{saved, sibling, other}, Aud: audience(nil, nil), Since: inboxAt.Add(-24 * time.Hour),
		Decided: []BlockedRequest{
			req(1, "1", "a.example", AllowedTaskSpec, "Ken", decidedAt),
			req(2, "2", "a.example", AllowedTaskSpec, "Ken", decidedAt),
			req(3, "1", "b.example", Dismissed, "Mia", decidedAt.Add(time.Minute)),
			req(4, "3", "c.example", Dismissed, "Ana", decidedAt),
			req(5, "1", "old.example", Dismissed, "Mia", inboxAt.Add(-48*time.Hour)),
		},
	})
	if len(got.Waiting) != 0 {
		t.Fatalf("a decided request waits: %v", inboxIDs(got.Waiting))
	}
	var rows []string
	for _, it := range got.Done {
		rows = append(rows, string(it.Blocked[0].Decision)+" "+it.Blocked[0].Host+" "+it.Blocked[0].DecidedBy+" x"+strconv.Itoa(len(it.Blocked)))
		if it.Kind != InboxDecided || !it.DoneAt.Equal(it.Blocked[0].DecidedAt) {
			t.Errorf("item %+v is not a decision done at its decided time", it)
		}
	}
	if want := "dismissed b.example Mia x1, allowed_task_spec a.example Ken x2"; strings.Join(rows, ", ") != want {
		t.Fatalf("done = %q, want %q: one row per host and decision, latest first, only those that reach Mia and fall in the window", strings.Join(rows, ", "), want)
	}
}

func TestATerminalPromptReachesItsStarterAloneWhileTheAgentWaitsAtIt(t *testing.T) {
	mine, byEvent, ended, left := askTask("", "Mia"), askTask("", EventPerson("github")), askTask("", "Mia"), askTask("", "Mia")
	mine.ID, byEvent.ID, ended.ID, left.ID = "1", "2", "3", "4"
	mine.State, byEvent.State, ended.State, left.State = Running, Running, Done, Running
	prompts := map[TaskID]time.Time{"1": inboxAt, "2": inboxAt, "3": inboxAt}
	in := InboxInput{Tasks: []Task{mine, byEvent, ended, left}, Prompts: prompts, Aud: audience(nil, []Person{"Ana"}), Since: inboxAt.Add(-time.Hour)}
	in.Me = "Mia"
	got := InboxOf(in).Waiting
	if len(got) != 1 || got[0].Kind != InboxPrompt || got[0].Task.ID != "1" || got[0].Why != "You started this task" || !got[0].At.Equal(inboxAt) {
		t.Fatalf("the starter's Inbox holds %+v, want the one prompt of task 1", got)
	}
	in.Me = "Ana"
	if got := InboxOf(in).Waiting; len(got) != 0 {
		t.Errorf("another person's Inbox holds %+v", got)
	}
}

func TestAFailedPrepareIsAnItemUnlessItsTaskAlreadyWaitsForMeAsAnEndedTask(t *testing.T) {
	prep := askTask("", EventPerson("setup"))
	prep.ID, prep.State, prep.EndedAt = "9", Failed, inboxAt
	row := WarmRow{Phase: WarmFailed, Failure: "boom", Task: "9", EndedAt: inboxAt}
	in := InboxInput{Me: "Ken", Prepares: []PrepareFailure{{Task: prep, Row: row}}, Aud: audience(nil, nil), Since: inboxAt.Add(-time.Hour)}
	got := InboxOf(in).Waiting
	if len(got) != 1 || got[0].Kind != InboxPrepare || got[0].Prepare.Failure != "boom" || got[0].At != inboxAt || !strings.HasPrefix(got[0].Why, "You can push to ") {
		t.Fatalf("waiting = %+v", got)
	}
	if got[0].Ended() {
		t.Error("a failed Prepare is settled by a later Prepare, not by opening it")
	}
	prep.StartedBy = "Mia"
	in.Me, in.Tasks, in.Aud = "Mia", []Task{prep}, audience(nil, nil)
	in.Prepares = []PrepareFailure{{Task: prep, Row: row}}
	if got := InboxOf(in).Waiting; len(got) != 1 || got[0].Kind != InboxFailed {
		t.Errorf("a person's own ended Prepare task is listed twice: %+v", got)
	}
}

func TestARepositoryHasAPrepareFailureOnlyWhenNoMachineIsReadyOrPreparingAndItCanBePrepared(t *testing.T) {
	failed := WarmRow{Phase: WarmFailed, Task: "3", QueuedAt: inboxAt, EndedAt: inboxAt.Add(time.Minute)}
	ready := WarmRow{Phase: WarmReady, BuiltAt: inboxAt.Add(-time.Hour), QueuedAt: inboxAt.Add(-time.Hour)}
	under := WarmRow{Phase: WarmPreparing, QueuedAt: inboxAt.Add(2 * time.Minute)}
	repo := func(rows ...[]WarmRow) RepositoryInfo {
		info := RepositoryInfo{Allowed: true, Setup: "make setup"}
		for _, r := range rows {
			info.Machines = append(info.Machines, RepositoryMachine{Rows: r})
		}
		return info
	}
	for name, tc := range map[string]struct {
		info RepositoryInfo
		want bool
	}{
		"failed on its only machine":                  {repo([]WarmRow{failed}), true},
		"failed on one machine, none ready elsewhere": {repo([]WarmRow{failed}, nil), true},
		"failed on one machine, ready on another":     {repo([]WarmRow{failed}, []WarmRow{ready}), false},
		"a newer ready state":                         {repo([]WarmRow{failed, {Phase: WarmReady, QueuedAt: inboxAt.Add(time.Hour), BuiltAt: inboxAt.Add(time.Hour)}}), false},
		"preparing again":                             {repo([]WarmRow{failed, under}), false},
		"no setup command":                            {RepositoryInfo{Allowed: true, Machines: repo([]WarmRow{failed}).Machines}, false},
		"not on the allowed list":                     {RepositoryInfo{Setup: "make setup", Machines: repo([]WarmRow{failed}).Machines}, false},
		"no machine":                                  {repo(), false},
	} {
		if got := tc.info.PrepareFailure() != nil; got != tc.want {
			t.Errorf("%s: failure = %v, want %v", name, got, tc.want)
		}
	}
}

func TestAHeldBoxsOwnRefusalsAreOneItemForItsMakerAlone(t *testing.T) {
	box := Box{ID: 3, Key: HeldBoxKey(3), Owner: "Mia", Name: "api", State: HeldBoxRunning}
	gone := box
	gone.ID, gone.Key, gone.State = 4, HeldBoxKey(4), HeldBoxDeleted
	decided := refused(3, box.Key, "done.example", 0, 3*time.Minute)
	decided.Decision = AllowedBox
	in := []BlockedRequest{
		refused(1, box.Key, "old.example", 0, time.Minute), refused(2, box.Key, "new.example", 0, 2*time.Minute), decided,
		refused(4, gone.Key, "gone.example", 0, time.Minute),
	}
	items := func(me Person) []InboxItem {
		return InboxOf(InboxInput{Me: me, Blocked: in, Boxes: []Box{box, gone}, Aud: audience(nil, nil), Since: inboxAt.Add(-time.Hour)}).Waiting
	}
	got := items("Mia")
	if len(got) != 1 || got[0].Box == nil || got[0].Box.Name != "api" || got[0].Kind != InboxBlocked || hostRows(got[0]) != "new.example 1, old.example 1" || !got[0].At.Equal(inboxAt.Add(2*time.Minute)) {
		t.Fatalf("the maker's items = %+v, want one for Box api with its two undecided hosts, newest first", got)
	}
	if got[0].On() != nil {
		t.Errorf("a Box's item is on tasks %v, want none", got[0].On())
	}
	if ken := items("Ken"); len(ken) != 0 {
		t.Fatalf("someone else got %+v", ken)
	}
}
