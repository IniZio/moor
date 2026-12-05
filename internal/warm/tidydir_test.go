package warm_test

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARootStateStaysBesideANewerPerRepositoryOneForTheTasksThatStillLayOutAtTheRoot(t *testing.T) {
	ms := []domain.Machine{{ID: "m1"}}
	r, _ := tidyRig(t, ms...)
	ctx := context.Background()
	r.svc.Wait()
	ms[0].Layout = domain.MachineLayoutRoot
	r.svc.Pick(ctx, shop, domain.LayoutRoot, "m1", true)
	r.svc.Wait()
	root := r.built("m1", "").Row.Key
	ms[0].Layout = domain.MachineLayoutPerRepo
	r.svc.Pick(ctx, shop, domain.LayoutPerRepo, "m1", true)
	r.svc.Wait()
	perRepo := r.built("m1", "").Row.Key
	rm := &removal{}
	r.tidy("m1", false, rm)
	if got := rm.askedKeys(); len(got) != 0 {
		t.Errorf("the machine was asked to remove %v, want the root state %s kept beside the per-repo one %s", got, root[:6], perRepo[:6])
	}
	if rows := r.rows(shop, "m1"); !slices.ContainsFunc(rows, func(w domain.WarmRow) bool { return w.Key == root }) {
		t.Errorf("the root state's row went: %v", phases(rows))
	}
}
