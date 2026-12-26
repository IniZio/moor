package main

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const shopName = "example-org/shop-web"

// link links login's GitHub account, by the number the fake gives it, to person.
func (r *hookRig) link(login string, person domain.Person) {
	r.t.Helper()
	_, db := r.tasks()
	a := domain.Account{Surface: domain.SurfaceGitHub, ID: strconv.FormatInt(githubtest.UserID(login), 10), Login: login}
	if err := db.Link(context.Background(), a, person, time.Now()); err != nil {
		r.t.Fatal(err)
	}
}

// threadTasks lists the tasks on the thread of number.
func (r *hookRig) threadTasks(number int) []domain.Task {
	r.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, "SELECT id FROM tasks WHERE thread = $1 ORDER BY id", string(domain.ThreadOf(shopWeb, number)))
	if err != nil {
		r.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		r.t.Fatal(err)
	}
	_, db := r.tasks()
	out := make([]domain.Task, len(ids))
	for i, id := range ids {
		if out[i], err = db.Load(ctx, domain.TaskID(id)); err != nil {
			r.t.Fatal(err)
		}
	}
	return out
}

func (r *hookRig) send(hook githubtest.Hook, ev githubtest.CommentEvent) answered {
	r.t.Helper()
	got := sendAll(r.t, r.fake, ev, hook)[0]
	r.t.Logf("delivery %s by %s on #%d: duplicate=%v outcome=%q", ev.DeliveryID, ev.Commenter, ev.Number, got.Duplicate, got.Outcome)
	return got
}

func TestAWritersMentionOnAPullRequestNoTaskOwnsStartsOneTaskOnTheirOwnKey(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	r.link("kai", "Mia")
	got := r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: 90, Commenter: "kai", Body: "@moor-app why does checkout fail on this branch?", DeliveryID: "start-1"})
	tasks := r.threadTasks(90)
	if len(tasks) != 1 {
		t.Fatalf("%d tasks on #90, want 1", len(tasks))
	}
	task := tasks[0]
	if got.Outcome != "started task "+string(task.ID) || task.StartedBy != "Mia" || task.Ref != "refs/pull/90/head" {
		t.Fatalf("outcome %q, task %+v; want Mia's task on #90's head", got.Outcome, task)
	}
	if holder, ok := task.KeyHolder(); !ok || holder != "Mia" {
		t.Errorf("the task runs on %q's key (%v), want Mia's own", holder, ok)
	}
	_, db := r.tasks()
	rows, err := db.EventsAfter(context.Background(), task.ID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	lines := linesFromOutside(t, rows)
	if len(lines) != 1 || lines[0].Text != "why does checkout fail on this branch?" || lines[0].Held != "" || task.Prompt != lines[0].Line() {
		t.Fatalf("lines from GitHub %+v, prompt %q; want the comment without the mention once, as the prompt", lines, task.Prompt)
	}
	if owed := domain.LinesOwed(rows); len(owed) != 0 {
		t.Errorf("the runner is owed %+v after the prompt, want nothing", owed)
	}
}

func TestLaterMentionsInAThreadReachTheTaskAMentionStarted(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	r.link("kai", "Mia")
	for _, c := range []struct {
		name   string
		number int
		issue  bool
	}{{"pull request", 90, false}, {"issue", 40, true}} {
		first := r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: c.number, Issue: c.issue, Commenter: "kai", Body: "@moor-app look into the cart", DeliveryID: c.name + "-1"})
		second := r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: c.number, Issue: c.issue, Commenter: "kai", Body: "@moor-app and the totals", DeliveryID: c.name + "-2"})
		tasks := r.threadTasks(c.number)
		if len(tasks) != 1 || first.Outcome != "started task "+string(tasks[0].ID) || second.Outcome != "passed to task "+string(tasks[0].ID) {
			t.Errorf("%s: %d tasks, outcomes %q then %q; want one task that hears the second", c.name, len(tasks), first.Outcome, second.Outcome)
		}
	}
}

func TestOneDeliveryTwiceOnTwoPortalsStartsOneTask(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	second := secondPortal(t, r)
	r.link("kai", "Mia")
	ev := githubtest.CommentEvent{Repo: shopName, Number: 90, Commenter: "kai", Body: "@moor-app add a test", DeliveryID: "same-start"}
	ev.CommentID = r.fake.AddComment(githubtest.Comment{Repo: shopName, Number: 90, Author: "kai", Body: ev.Body})
	replies := append(sendAll(t, r.fake, ev, hook, second), sendAll(t, r.fake, ev, hook, second)...)
	if firsts := firstTakers(t, replies); firsts != 1 {
		t.Errorf("%d portals took the delivery as new, want 1", firsts)
	}
	if tasks := r.threadTasks(90); len(tasks) != 1 {
		t.Fatalf("%d tasks from one delivery sent four times to two portals, want 1", len(tasks))
	}
}

func TestTwoWritersMentioningOnANewThreadAtOnceStartOneTask(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	second := secondPortal(t, r)
	r.fake.SetPermission(shopName, "ria", "write")
	r.link("kai", "Mia")
	r.link("ria", "Ken")
	for round, number := range []int{41, 42, 43} {
		evs := []githubtest.CommentEvent{
			{Repo: shopName, Number: number, Issue: true, Commenter: "kai", Body: "@moor-app why is the cart empty?", DeliveryID: fmt.Sprintf("kai-%d", round)},
			{Repo: shopName, Number: number, Issue: true, Commenter: "ria", Body: "@moor-app also check the totals", DeliveryID: fmt.Sprintf("ria-%d", round)},
		}
		var wg sync.WaitGroup
		got := make([]answered, len(evs))
		for i, ev := range evs {
			wg.Go(func() { got[i] = sendAll(t, r.fake, ev, []githubtest.Hook{hook, second}[i])[0] })
		}
		wg.Wait()
		tasks := r.threadTasks(number)
		if len(tasks) != 1 {
			t.Fatalf("round %d: %d tasks on one thread after two writers at once, want 1 (%+v)", round, len(tasks), got)
		}
		_, db := r.tasks()
		rows, err := db.EventsAfter(context.Background(), tasks[0].ID, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if lines := linesFromOutside(t, rows); len(lines) != 2 {
			t.Errorf("round %d: the task holds %d lines from GitHub, want both writers' (%+v)", round, len(lines), got)
		}
		t.Logf("round %d: outcomes %q and %q", round, got[0].Outcome, got[1].Outcome)
	}
}

func TestAnUnconnectedWritersMentionWaitsThenStartsOnceTheyConnect(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	got := r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: 40, Issue: true, Commenter: "kai", Body: "@moor-app why does checkout fail?", DeliveryID: "wait-1"})
	comment := r.fake.Comments()[0].ID
	want := fmt.Sprintf("waiting: kai's GitHub account is not connected to moor (comment %d by GitHub user %d)", comment, githubtest.UserID("kai"))
	if got.Outcome != want || len(r.threadTasks(40)) != 0 {
		t.Fatalf("outcome %q with %d tasks, want %q and none", got.Outcome, len(r.threadTasks(40)), want)
	}
	r.checkRow("the waiting mention", "wait-1", want)
	r.link("kai", "Mia")
	c := domain.Comment{
		Repo: shopWeb, Number: 40, OnIssue: true, ID: comment, AuthorID: githubtest.UserID("kai"), Action: domain.CommentCreated, Author: "kai",
		Text: "@moor-app why does checkout fail?", Ask: "why does checkout fail?", Mentions: true, CanWrite: true, Surface: "GitHub",
		URL: fmt.Sprintf("https://github.com/%s/issues/40#issuecomment-%d", shopName, comment),
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := r.portal.events.Resume(context.Background(), github.Source, c); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	tasks := r.threadTasks(40)
	if len(tasks) != 1 || tasks[0].StartedBy != "Mia" || tasks[0].Ref != "" {
		t.Fatalf("tasks %+v after three resumes at once, want one of Mia's on the default branch", tasks)
	}
	_, db := r.tasks()
	rows, err := db.EventsAfter(context.Background(), tasks[0].ID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if lines := linesFromOutside(t, rows); len(lines) != 1 {
		t.Fatalf("the task holds the comment %d times after three resumes at once, want once", len(lines))
	}
	r.checkRow("the resumed mention", "wait-1", "started task "+string(tasks[0].ID))
}

func TestAReadersMentionOnANewThreadStoresWhatItDidAndStartsNothing(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	r.link("lee", "Lee")
	for i, issue := range []bool{false, true} {
		delivery := fmt.Sprintf("reader-%d", i)
		r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: 90 - 50*i, Issue: issue, Commenter: "lee", Body: "@moor-app add a test", DeliveryID: delivery})
		r.checkRow("a reader's mention", delivery, "ignored: lee cannot write to "+shopName)
	}
	if n := len(r.threadTasks(90)) + len(r.threadTasks(40)); n != 0 {
		t.Fatalf("a reader's mentions started %d tasks", n)
	}
}

func TestAForkPullRequestMentionStartsOnTheDefaultBranch(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	r.link("kai", "Mia")
	r.fake.AddPullRequest(githubtest.PullRequest{Repo: shopName, Number: 91, Title: "Faster cart", Author: "ana", SHA: "9a8b7c6d5e4f", Branch: "cart", Fork: "ana/shop-web"})
	r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: 91, Commenter: "kai", Body: "@moor-app review this", DeliveryID: "fork-1"})
	tasks := r.threadTasks(91)
	if len(tasks) != 1 || tasks[0].Ref != "" || tasks[0].Commit != "" {
		t.Fatalf("tasks %+v, want one on the default branch", tasks)
	}
}

func TestAMentionThatBeginsWithASavedTasksNameStartsIt(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	r.link("kai", "Mia")
	r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: 90, Commenter: "kai", Body: "@moor-app code review, the cart only", DeliveryID: "saved-1"})
	tasks := r.threadTasks(90)
	if len(tasks) != 1 || tasks[0].Spec == nil || tasks[0].Spec.Name != "Code review" || tasks[0].StartedBy != "Mia" || tasks[0].Ref != "refs/pull/90/head" {
		t.Fatalf("tasks %+v, want Mia's Code review on #90", tasks)
	}
	_, db := r.tasks()
	rows, err := db.EventsAfter(context.Background(), tasks[0].ID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if owed := domain.LinesOwed(rows); len(owed) != 1 || owed[0].Waits != domain.HeldStart {
		t.Fatalf("owed %+v, want the rest of the comment held for the start", owed)
	}
}
