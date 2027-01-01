package warm_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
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

func TestAWarmStateABoxStillUsesStaysPastADay(t *testing.T) {
	r, _ := tidyRig(t)
	r.svc.Pick(context.Background(), shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	key := r.built("m1", "").Row.Key
	r.clock.Advance(warm.Recent + time.Hour)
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
	r.clock.Advance(warm.Recent + time.Hour)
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
