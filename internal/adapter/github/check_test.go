package github_test

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func checkTarget(t *testing.T, r *rig) domain.CheckTarget {
	t.Helper()
	deliver(r.hook, "pull_request", "d-1", prPayload("opened", nil), secret)
	target, ok := r.adapter.CheckTarget(r.sink.got[0].Occurrence.Event)
	if !ok || target.Repo != "example-org/shop-web" || target.Rev != "5f0e2b19c4d7" {
		t.Fatalf("target %+v, %v", target, ok)
	}
	return target
}

func TestACheckIsMadeInProgressOnTheHeadCommitThenFoundByTheTaskAndEnded(t *testing.T) {
	r := newRig(t)
	target := checkTarget(t, r)
	ctx := context.Background()
	c := domain.Check{Name: "moor / PR evidence", ExternalID: "7", RunURL: "https://portal.example.test/tasks/7"}
	if _, found, err := r.adapter.FindCheck(ctx, target, c); err != nil || found {
		t.Fatalf("found a check before any: %v %v", found, err)
	}
	if _, err := r.adapter.CreateCheck(ctx, target, c); err != nil {
		t.Fatal(err)
	}
	// A second process knows nothing the first kept, so it finds the check by what GitHub holds.
	other, err := github.New(github.Config{AppID: 17, Key: mustKey(t), WebhookSecret: []byte(secret), APIBase: r.fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	id, found, err := other.FindCheck(ctx, target, c)
	if err != nil || !found {
		t.Fatalf("found %v, %v", found, err)
	}
	c.Finished, c.Conclusion, c.Title, c.ResultURL = true, domain.CheckSuccess, "8 passed", "https://results.example/pages/7"
	if err := other.UpdateCheck(ctx, target, id, c); err != nil {
		t.Fatal(err)
	}
	runs := r.fake.CheckRuns()
	if len(runs) != 1 {
		t.Fatalf("%d check runs", len(runs))
	}
	want := githubtest.CheckRun{ID: runs[0].ID, Repo: "example-org/shop-web", HeadSHA: "5f0e2b19c4d7", Name: "moor / PR evidence", ExternalID: "7", Status: "completed", Conclusion: "success", Title: "8 passed", DetailsURL: "https://results.example/pages/7"}
	if runs[0] != want {
		t.Errorf("run %+v, want %+v", runs[0], want)
	}
}

func TestACheckInProgressLinksTheRunPageAndABadResultLinkFallsBackToIt(t *testing.T) {
	r := newRig(t)
	target := checkTarget(t, r)
	ctx := context.Background()
	c := domain.Check{Name: "moor / PR evidence", ExternalID: "7", RunURL: "https://portal.example.test/tasks/7"}
	if _, err := r.adapter.CreateCheck(ctx, target, c); err != nil {
		t.Fatal(err)
	}
	if got := r.fake.CheckRuns()[0]; got.Status != "in_progress" || got.DetailsURL != c.RunURL {
		t.Errorf("run %+v", got)
	}
	c.Finished, c.Conclusion, c.Title, c.ResultURL = true, domain.CheckNeutral, "done", "javascript:alert(1)"
	id, _, _ := r.adapter.FindCheck(ctx, target, c)
	if err := r.adapter.UpdateCheck(ctx, target, id, c); err != nil {
		t.Fatal(err)
	}
	if got := r.fake.CheckRuns()[0]; got.Status != "completed" || got.DetailsURL != c.RunURL {
		t.Errorf("run %+v", got)
	}
}

func TestAnAppWithoutChecksWriteIsRefusedAndTheErrorNamesThePermission(t *testing.T) {
	r := newRig(t)
	target := checkTarget(t, r)
	r.fake.DenyChecks(true)
	_, err := r.adapter.CreateCheck(context.Background(), target, domain.Check{Name: "moor / PR evidence", ExternalID: "7"})
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "checks: write") {
		t.Fatalf("error %v", err)
	}
	if len(r.fake.CheckRuns()) != 0 {
		t.Errorf("a refused call made a check")
	}
}

func TestAnEventThatIsNotAPullRequestHasNoCheckTarget(t *testing.T) {
	r := newRig(t)
	if _, ok := r.adapter.CheckTarget(domain.Event{Source: github.Source, Group: "example-org/shop-web", Rev: "abc", Context: []byte("{}")}); ok {
		t.Error("a target for an event with no pull request")
	}
}
