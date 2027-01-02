package warm_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWarmStateUnusedForADayGoesWithItsRowAndASecondTidyDoesNothing(t *testing.T) {
	r, _ := tidyRig(t)
	r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	key := r.built("m1", "").Row.Key
	rm := &removal{}
	r.clock.Advance(23 * time.Hour)
	r.tidy("m1", false, rm)
	if len(rm.askedKeys()) != 0 || len(r.rows(shop, "m1")) != 1 {
		t.Fatalf("unused 23 hours, the machine was asked to remove %v, rows %v", rm.askedKeys(), phases(r.rows(shop, "m1")))
	}
	r.clock.Advance(2 * time.Hour)
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); !slices.Equal(got, []string{key}) || len(r.rows(shop, "m1")) != 0 {
		t.Fatalf("unused 25 hours, the machine was asked to remove %v, rows %v, want %s gone with its row", got, phases(r.rows(shop, "m1")), key[:6])
	}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); len(got) != 1 || len(r.rows(shop, "m1")) != 0 {
		t.Errorf("a second tidy asked %v, rows %v, want nothing more", got, phases(r.rows(shop, "m1")))
	}
	if p := r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true); p.Use != nil || p.Cold != domain.ColdNone {
		t.Errorf("the next task picked %+v, want a cold start", p)
	}
}

func TestARepositoryWhoseStateWentUnusedIsNotPreparedAgainUntilItsNextTask(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	for _, m := range []domain.RunnerID{"m1", "m2"} {
		r.svc.Pick(ctx, shop, domain.LayoutPerRepo, m, true)
		r.svc.Wait()
		r.built(m, "")
	}
	r.mem.Ran(shop, "m1", r.clock.Now())
	r.clock.Advance(domain.WarmKeepUnused + time.Hour)
	r.mem.Ran(shop, "m2", r.clock.Now().Add(-time.Hour))
	r.tidy("m1", false, &removal{})
	r.tidy("m2", false, &removal{})
	newKey := r.newKey()
	for name, again := range map[string]func(){
		"a sweep": r.svc.Soon, "a push": func() { r.svc.Pushed(shop, "main") }, "changed settings": func() { r.svc.Changed(shop) },
	} {
		again()
		if rows := r.rows(shop, "m1"); len(rows) != 0 {
			t.Errorf("after %s m1, where shop ran 25 hours ago, has %v, want nothing", name, phases(rows))
		}
		if rows := r.rows(shop, "m2"); !slices.ContainsFunc(rows, func(w domain.WarmRow) bool { return w.Key == newKey }) {
			t.Errorf("after %s m2, where shop ran an hour ago, has %v, want the new key queued", name, phases(rows))
		}
	}
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Key != newKey {
		t.Errorf("after its next task m1 has %v, want the new key queued", phases(rows))
	}
}

func TestKnownNamesEachRowOfTheMachineWhateverItsPhase(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	queued, err := r.svc.Known(ctx, "m1")
	if err != nil || len(queued) != 1 {
		t.Fatalf("a queued build: known %v, %v, want its key", queued, err)
	}
	key := r.built("m1", "").Row.Key
	if got, err := r.svc.Known(ctx, "m1"); err != nil || !slices.Equal(got, []string{key}) || got[0] != queued[0] {
		t.Errorf("a ready state: known %v, %v, want %s", got, err, key[:6])
	}
	if got, err := r.svc.Known(ctx, "m2"); err != nil || len(got) != 0 {
		t.Errorf("a machine with no rows: known %v, %v, want none", got, err)
	}
}

func TestAWarmStateABoxStillUsesStaysPastADay(t *testing.T) {
	r, _ := tidyRig(t)
	r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	key := r.built("m1", "").Row.Key
	r.clock.Advance(domain.WarmKeepUnused + time.Hour)
	rm := &removal{busy: []string{key}}
	r.tidy("m1", false, rm)
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Key != key {
		t.Errorf("a Box still uses the state, yet its row went: %v", phases(rows))
	}
}

func TestAWarmStateAStartJustChoseStaysThoughUnusedForADayBefore(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	key := r.built("m1", "").Row.Key
	r.clock.Advance(domain.WarmKeepUnused + time.Hour)
	if p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true); p.Use == nil || p.Use.Key != key {
		t.Fatalf("the start picked %+v, want %s", p, key[:6])
	}
	rm := &removal{}
	r.tidy("m1", false, rm)
	if len(rm.askedKeys()) != 0 || len(r.rows(shop, "m1")) != 1 {
		t.Errorf("a start just chose the state, yet the machine was asked to remove %v", rm.askedKeys())
	}
}

func TestAWarmStateCountsItsDayFromWhenItWasSavedToo(t *testing.T) {
	r, _ := tidyRig(t)
	ctx := context.Background()
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	oldKey := r.built("m1", "").Row.Key
	r.clock.Advance(23 * time.Hour)
	newKey := r.newKey()
	r.svc.Pushed(shop, "main")
	r.svc.Wait()
	r.built("m1", "")
	r.clock.Advance(2 * time.Hour)
	rm := &removal{}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); !slices.Equal(got, []string{oldKey}) {
		t.Fatalf("25 hours after the last task and 2 after the newer save, asked %v, want only the older %s", got, oldKey[:6])
	}
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Key != newKey {
		t.Fatalf("rows %v, want the state saved 2 hours ago", phases(rows))
	}
	r.clock.Advance(23 * time.Hour)
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); !slices.Equal(got, []string{oldKey, newKey}) || len(r.rows(shop, "m1")) != 0 {
		t.Errorf("25 hours after its save, asked %v, rows %v, want %s gone", got, phases(r.rows(shop, "m1")), newKey[:6])
	}
}
