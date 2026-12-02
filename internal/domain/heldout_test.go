package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHeldOutLossNeedsFewerPassesOnCasesBothArmsJudged(t *testing.T) {
	row := func(c string, arm domain.TryArm, verdict string, tokens int64) domain.TryRow {
		return domain.TryRow{TryTask: domain.TryTask{Case: c, Arm: arm}, Verdict: verdict, Usage: &domain.Usage{Tokens: tokens}, Minutes: 1}
	}
	cases := []struct {
		name string
		rows []domain.TryRow
		want domain.HeldOutVerdict
	}{
		{"cand fails a case base passes", []domain.TryRow{row("a", "cand", "fail", 1), row("a", "base", "pass", 1)}, domain.HeldOutVerdict{Ended: true, Lost: true, Judged: 1, Base: 1}},
		{"both pass", []domain.TryRow{row("a", "cand", "pass", 1), row("a", "base", "pass", 1)}, domain.HeldOutVerdict{Ended: true, Judged: 1, Cand: 1, Base: 1}},
		{"no result line is noise", []domain.TryRow{row("a", "cand", "done", 1), row("a", "base", "pass", 1)}, domain.HeldOutVerdict{Ended: true}},
		{"a failed task is noise", []domain.TryRow{row("a", "cand", "failed", 1), row("a", "base", "pass", 1)}, domain.HeldOutVerdict{Ended: true}},
		{"tokens never decide", []domain.TryRow{row("a", "cand", "pass", 900), row("a", "base", "pass", 100)}, domain.HeldOutVerdict{Ended: true, Judged: 1, Cand: 1, Base: 1}},
		{"a loss and a win cancel", []domain.TryRow{row("a", "cand", "fail", 1), row("a", "base", "pass", 1), row("b", "cand", "pass", 1), row("b", "base", "fail", 1)}, domain.HeldOutVerdict{Ended: true, Judged: 2, Cand: 1, Base: 1}},
		{"still running", []domain.TryRow{row("a", "cand", "fail", 1), {TryTask: domain.TryTask{Case: "a", Arm: "base"}, Verdict: "running", Minutes: -1}}, domain.HeldOutVerdict{}},
	}
	for _, c := range cases {
		if got := domain.JudgeHeldOut(c.rows); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestTheHeldOutPlanIsOneTryPerSpecEachInputOnce(t *testing.T) {
	specs, inputs := domain.HeldOutPlan([]domain.HeldOutCase{{"dep", "a/x"}, {"pr", "https://f/a/y/pull/1"}, {"dep", "a/z"}, {"dep", "a/x"}})
	if !reflect.DeepEqual(specs, []string{"dep", "pr"}) || !reflect.DeepEqual(inputs, map[string][]string{"dep": {"a/x", "a/z"}, "pr": {"https://f/a/y/pull/1"}}) {
		t.Fatalf("specs %v inputs %v", specs, inputs)
	}
}

func TestARunTakesItsPullRequestOrElseItsRepository(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "acme/shop"}
	pr := &domain.Event{Context: []byte(`{"pull_request":{"html_url":"https://github.com/acme/shop/pull/9"}}`)}
	for want, tk := range map[string]domain.Task{"https://github.com/acme/shop/pull/9": {Repo: repo, Event: pr}, "github.com/acme/shop": {Repo: repo}} {
		if got := domain.RunInput(tk); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestAHomeCommitNamesThePullRequestItMerged(t *testing.T) {
	cases := map[string]int{
		"Merge pull request #12 from acme/moor/task-7-ab12\n\nTighter prompt": 12,
		"Tighter prompt (#31)\n\n* edit":                                      31,
		"edit skills by hand":                                                 0,
	}
	for msg, want := range cases {
		if n, ok := domain.MergedPull(msg); n != want || ok != (want != 0) {
			t.Errorf("%q: %d %v, want %d", msg, n, ok, want)
		}
	}
}
