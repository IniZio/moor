package domain

import (
	"testing"
	"time"
)

func TestAPreparedStateGoesThroughEachPhaseOnceAndMayFailFromAnyOfThem(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	row := WarmRow{Key: "k1", Phase: WarmPreparing}
	for _, s := range []PrepareStep{{From: WarmPreparing}, {From: WarmSaving, State: WarmState{Image: "img", Volume: "vol", BuiltAt: now}}, {From: WarmChecking, Output: "done"}} {
		want := row
		want.Phase, want.Failure, want.Image, want.Volume, want.BuiltAt, want.EndedAt = WarmFailed, "boom", "", "", time.Time{}, now
		if failed, _ := row.Prepared(PrepareStep{From: s.From, Failure: "boom"}, now); failed != want {
			t.Errorf("a failure from %s gave %+v", s.From, failed)
		}
		next, _ := row.Prepared(s, now)
		if again, ok := next.Prepared(s, now); ok || again != next {
			t.Errorf("a step from %s told twice moved %s to %s", s.From, next.Phase, again.Phase)
		}
		row = next
	}
	if row.Phase != WarmReady || row.Image != "img" || row.Output != "done" || !row.EndedAt.Equal(now) {
		t.Errorf("the offered state is %+v", row)
	}
}

func TestAProposalOfAPrepareTaskNobodyStartedReachesThoseWhoCanPush(t *testing.T) {
	task := askTask("", "event:setup")
	task.Prepare = &Prepare{Machine: "m1", Key: "k1"}
	if got := reachLine(audience(nil, []Person{"Mia"}).AskTo(task, Ask{Text: "?"})); got != "Mia:push on shop-web" {
		t.Errorf("to = %q", got)
	}
}
