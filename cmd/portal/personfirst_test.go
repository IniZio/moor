package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestWithEverySlotHeldByBotChecksAPersonsTaskStartsAheadOfTheBotCheckQueuedBeforeIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	if _, err := p.store().SaveTaskSpec(ctx, domain.TaskSpecWrite{File: "tasks/regression-check.yaml", Text: checkSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		check := fromSpec(seeded(fmt.Sprint(81+i), i, domain.Queued, ""), "regression-check")
		check.SpecVersion = 1
		p.seed(check)
	}
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.slots = 4
	m.run(t, p.addr)
	for _, id := range []domain.TaskID{"81", "82", "83", "84"} {
		eventually(t, "bot check "+string(id)+" running", stateIs(t, db, id, domain.Running))
	}
	person := p.startTask("Fix the checkout")
	p.stays(t, person, domain.Queued)
	close(m.sessions.end("81"))
	started := func(id domain.TaskID) bool { got, _ := db.Load(ctx, id); return got.State != domain.Queued }
	eventually(t, "a queued task started once a slot freed", func() bool { return started(person) || started("85") })
	if started("85") {
		t.Fatalf("bot check 85, queued first, took the free slot; the person's task %s should have", person)
	}
	p.stays(t, "85", domain.Queued)
}

func TestAPullRequestABotOpenedMakesTasksNobodyWaitsOnAndOneAPersonOpenedMakesTasksAPersonWaitsOn(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	srv := httptest.NewServer(r.handler)
	t.Cleanup(srv.Close)
	hook := githubtest.Hook{URL: srv.URL + "/hooks/github", Secret: hookSecret}
	for n, author := range map[int]string{91: "dependabot[bot]", 92: "ana"} {
		r.fake.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-web", Number: n, Title: "Bump lodash", Author: author, SHA: fmt.Sprintf("%012d", n), Branch: fmt.Sprint("b", n)})
		sent, err := r.fake.SendPullRequest(hook, githubtest.PullRequestEvent{Action: "opened", Repo: "example-org/shop-web", Number: n})
		var reply hookReply
		if err != nil || sent.Status != http.StatusAccepted || json.Unmarshal([]byte(sent.Reply), &reply) != nil || len(reply.Tasks) == 0 {
			t.Fatalf("%s's pull request: %v, status %d, reply %s", author, err, sent.Status, sent.Reply)
		}
		for _, id := range reply.Tasks {
			if got := r.load(id).PersonWaits; got != (author == "ana") {
				t.Errorf("task %s of %s's pull request: person waits %v", id, author, got)
			}
		}
	}
}
