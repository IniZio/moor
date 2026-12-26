package machine

import (
	"context"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAWarmBuildRunsInTheTreeItsRowIsKeyedForWhateverTheRunnersProtocol(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	for _, dir := range []string{"", "shop-web"} {
		b := domain.WarmBuild{Row: domain.WarmRow{Key: "k", Repo: shop, Dir: dir}}
		h := &holding{c: &Control{}, proto: wire.ProtoPrefetch}
		if got := h.warmBuildOf(context.Background(), b).Dir; got != dir {
			t.Errorf("a row keyed for the tree in %q is sent as a build in %q", dir, got)
		}
	}
}

// liveEnv are the variables the settings give every task's Box on shop-web, as the live service's rules do.
func liveEnv(repo domain.Repo) []wire.EnvVar {
	return []wire.EnvVar{{Name: "GH_TOKEN", Value: "moor-placeholder-github-api"}, {Name: "GH_REPO", Value: string(repo.Path)}, {Name: "GIT_AUTHOR_NAME", Value: "moor bot"}}
}

func TestAWarmBuildGetsTheBoxVariablesTheSettingsGiveATaskOnItsRepositoryWithNoGrants(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	var asked []domain.Task
	c := &Control{cfg: ControlConfig{BoxEnv: func(_ context.Context, t domain.Task) []wire.EnvVar {
		asked = append(asked, t)
		return liveEnv(t.Repo)
	}}}
	b := domain.WarmBuild{Row: domain.WarmRow{Key: "k", Repo: shop}}
	got := (&holding{c: c, proto: wire.ProtoWarmEnv}).warmBuildOf(context.Background(), b)
	if !reflect.DeepEqual(got.BoxEnv, liveEnv(shop)) {
		t.Errorf("a build on shop-web is sent the Box variables %v, want a task's %v", got.BoxEnv, liveEnv(shop))
	}
	if len(asked) != 1 || asked[0].Repo != shop || asked[0].ID != b.Row.Build() || len(asked[0].Repos) != 0 {
		t.Errorf("the variables were read for %+v, want the build on shop-web with no grants", asked)
	}
	if old := (&holding{c: c, proto: wire.ProtoHandover}).warmBuildOf(context.Background(), b); old.BoxEnv != nil {
		t.Errorf("a runner before ProtoWarmEnv, which decodes strictly, is sent the Box variables %v", old.BoxEnv)
	}
}
