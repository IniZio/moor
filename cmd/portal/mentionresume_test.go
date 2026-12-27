package main

import (
	"context"
	"fmt"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// Resume reads the waiting comment from GitHub again, with its writer's permission and their link, and starts nothing for
// a writer who lost write access, a comment edited to drop the mention, one deleted, one now by a bot, or a person who is
// not the writer. The writer themselves starts it.
func TestResumeReadsTheWaitingCommentFromGitHubAgain(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	ids := map[int]githubtest.Comment{}
	for n := 40; n <= 44; n++ {
		r.send(hook, githubtest.CommentEvent{Repo: shopName, Number: n, Issue: true, Commenter: "kai", Body: "@moor-app look", DeliveryID: fmt.Sprintf("w-%d", n)})
	}
	for _, c := range r.fake.Comments() {
		ids[c.Number] = c
	}
	r.link("kai", "Mia")
	r.link("lee", "Lee")
	rewrite := func(n int, edit func(*githubtest.Comment)) {
		c := ids[n]
		edit(&c)
		r.fake.RemoveComment(c.ID)
		r.fake.AddComment(c)
	}
	rewrite(41, func(c *githubtest.Comment) { c.Body = "never mind" })
	r.fake.RemoveComment(ids[42].ID)
	rewrite(43, func(c *githubtest.Comment) { c.Author = "moor-app[bot]" })
	resume := func(by domain.Person, n int) domain.InboundResult {
		res, err := r.portal.events.Resume(context.Background(), by, github.Source, shopWeb, ids[n].ID)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s resumes #%d: %+v", by, n, res)
		return res
	}
	r.fake.SetPermission(shopName, "kai", "read")
	lost := resume("Mia", 40)
	r.fake.SetPermission(shopName, "kai", "write")
	got := []domain.StartReason{lost.Reason, resume("Mia", 41).Reason, resume("Mia", 42).Reason, resume("Mia", 43).Reason, resume("Lee", 44).Reason}
	want := []domain.StartReason{domain.StartCannotWrite, domain.StartNoMention, domain.StartGone, domain.StartByBot, domain.StartNotAsker}
	if fmt.Sprint(got) != fmt.Sprint(want) || r.taskCount() != 0 {
		t.Fatalf("reasons %v with %d tasks, want %v and none started", got, r.taskCount(), want)
	}
	if res := resume("Mia", 44); len(res.Tasks) != 1 || res.Delivery != "w-44" || r.taskCount() != 1 {
		t.Fatalf("the writer's own resume: %+v with %d tasks, want w-44 started", res, r.taskCount())
	}
}
