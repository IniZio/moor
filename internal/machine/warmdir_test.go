package machine

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAWarmBuildRunsInTheTreeItsRowIsKeyedForWhateverTheRunnersProtocol(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	for _, dir := range []string{"", "shop-web"} {
		b := domain.WarmBuild{Row: domain.WarmRow{Key: "k", Repo: shop, Dir: dir}}
		h := &holding{c: &Control{}, proto: wire.ProtoPrefetch}
		if got := h.warmBuildOf(b).Dir; got != dir {
			t.Errorf("a row keyed for the tree in %q is sent as a build in %q", dir, got)
		}
	}
}
