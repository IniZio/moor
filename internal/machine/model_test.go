package machine

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheStartNamesTheTasksModelLastAmongTheDesksVariables(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	set := []wire.EnvVar{{Name: "MOOR_MODEL", Value: "small-1"}}
	k.h.c.cfg.DeskEnv = func(context.Context, domain.Task) []wire.EnvVar { return set }
	for model, want := range map[string][]wire.EnvVar{
		"":        set,
		"large-2": {set[0], {Name: "MOOR_MODEL", Value: "large-2"}},
	} {
		if got := k.h.startOf(context.Background(), domain.Task{ID: "t1", Model: model}).DeskEnv; !slices.Equal(got, want) {
			t.Errorf("model %q: desk variables %v, want %v", model, got, want)
		}
	}
}
