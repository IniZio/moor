package machine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// pickWarm gives every start the one pick it holds and records what it was asked.
type pickWarm struct {
	queueWarm
	pick   domain.WarmPick
	warmOK []bool
}

func (p *pickWarm) Pick(_ context.Context, _ domain.Repo, _ domain.Layout, _ domain.RunnerID, warmOK bool) domain.WarmPick {
	p.warmOK = append(p.warmOK, warmOK)
	return p.pick
}

func startWith(t *testing.T, w *pickWarm, proto int) (wire.TaskStart, []string) {
	t.Helper()
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.Warm = w
	k.h.proto = proto
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want 1", len(k.link.starts))
	}
	var notes []string
	for _, r := range k.mem.Events("t1") {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil {
			notes = append(notes, n.Text)
		}
	}
	return k.link.starts[0], notes
}

func TestAStartFromAReadyWarmStateNamesItToTheRunnerAndSaysSoUnderSetUp(t *testing.T) {
	ready := domain.WarmRow{Key: "3f9a2c77", Phase: domain.WarmReady, Image: "moor-warm:3f", Volume: "moor-warm-3f", Branch: "main", Commit: "8d1e04f9", BuiltAt: time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)}
	w := &pickWarm{pick: domain.WarmPick{Use: &ready}}
	s, notes := startWith(t, w, wire.ProtoWarm)
	if s.Warm == nil || s.Warm.Image != "moor-warm:3f" || s.Warm.Volume != "moor-warm-3f" || s.Warm.Key != "3f9a2c77" || s.Warm.Commit != "8d1e04f9" {
		t.Fatalf("the start named %+v", s.Warm)
	}
	want := domain.NoteText(domain.PhaseWarm, "Warm state 3f9a2c from main at 8d1e04f, built 2 days ago")
	if len(notes) != 1 || notes[0] != want || len(w.warmOK) != 1 || !w.warmOK[0] {
		t.Errorf("notes %q, want %q; asked with %v", notes, want, w.warmOK)
	}
}

func TestAStartSaysWhetherItsWarmStateIsCurrent(t *testing.T) {
	ready := domain.WarmRow{Key: "3f9a2c77", Phase: domain.WarmReady, Image: "moor-warm:3f", Branch: "main"}
	for _, current := range []bool{true, false} {
		s, _ := startWith(t, &pickWarm{pick: domain.WarmPick{Use: &ready, Current: current}}, wire.ProtoWarm)
		if s.Warm == nil || s.Warm.Current != current {
			t.Errorf("a pick current %v named %+v", current, s.Warm)
		}
	}
}

func TestAColdStartIsTheStartOfTodayAndSaysWhy(t *testing.T) {
	w := &pickWarm{pick: domain.WarmPick{Cold: domain.ColdOld}}
	s, notes := startWith(t, w, wire.ProtoImages)
	if s.Warm != nil || len(w.warmOK) != 1 || w.warmOK[0] {
		t.Fatalf("a runner at protocol 2 got %+v, asked with %v", s.Warm, w.warmOK)
	}
	if len(notes) != 1 || !strings.HasSuffix(notes[0], "Cold: "+domain.ColdOld) {
		t.Errorf("notes %q", notes)
	}
}
