package machine

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAWarmBuildRunsInTheRepositorysTreeOnAPrefetchRunnerOnly(t *testing.T) {
	b := domain.WarmBuild{Row: domain.WarmRow{Key: "k", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}}}
	for proto, want := range map[int]string{wire.ProtoPrefetch: "shop-web", wire.ProtoBoxExec: ""} {
		h := &holding{c: &Control{}, proto: proto}
		if got := h.warmBuildOf(b).Dir; got != want {
			t.Errorf("a runner of protocol %d is sent a build in %q, want %q", proto, got, want)
		}
	}
}
