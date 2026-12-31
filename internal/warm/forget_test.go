package warm_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAForgottenStateLeavesTheOtherHostsAndTheNextTaskThereQueuesItsBuild(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for _, m := range []domain.RunnerID{"m1", "m2"} {
		r.svc.Pick(ctx, shop, domain.LayoutPerRepo, m, true)
		r.svc.Wait()
		r.built(m, "")
	}
	key := r.key(shop)
	if err := r.svc.Forget(ctx, "m1", key); err != nil {
		t.Fatal(err)
	}
	if rows := r.rows(shop, "m1"); len(rows) != 0 {
		t.Fatalf("m1 keeps %v, want its row gone", phases(rows))
	}
	if rows := r.rows(shop, "m2"); len(rows) != 1 || rows[0].Phase != domain.WarmReady {
		t.Fatalf("m2 has %v, want its ready state kept", phases(rows))
	}
	if p := r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true); p.Use != nil || p.Cold != domain.ColdNone {
		t.Fatalf("the next task on m1 got %+v, want a cold start", p)
	}
	if rows := r.rows(shop, "m1"); len(rows) != 1 || rows[0].Phase != domain.WarmQueued {
		t.Errorf("m1 has %v after the next task, want its build queued", phases(rows))
	}
}
