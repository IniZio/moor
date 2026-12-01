package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAWarmStartGivesTheHostItsWarmState(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	ws := wire.WarmState{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", Commit: "8d1e04"}
	msg := startMsg("t1", 1, 1)
	msg.Warm = &ws
	if err := call(g.ctx, s, wire.KindTaskStart, msg, nil); err != nil {
		t.Fatal(err)
	}
	if got := g.host.warmed(); len(got) != 1 || got[0] == nil || *got[0] != ws {
		t.Fatalf("the host was told %+v, want the start's warm state", got)
	}
}

func warmBuildMsg() wire.WarmBuild {
	return wire.WarmBuild{
		Key: "k1", Task: "wb1", Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, Commit: "8d1e04", Setup: "make setup",
		Patches: []wire.Patch{{Name: "01-fix.patch", Diff: "diff"}}, Proxies: wire.ProxyAccess{Portal: "http://portal.invalid", BoxToken: "box.t"},
	}
}

func TestAWarmBuildAnswersTheStateTheHostBuiltFromTheRepositorysCloneURL(t *testing.T) {
	g := newRig(t)
	g.host.built = wire.WarmState{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", Commit: "8d1e04"}
	s, stop := g.startFake()
	defer stop()
	var got wire.WarmBuildReply
	if err := call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != g.host.built {
		t.Fatalf("the build answered %+v, want the host's %+v", got.State, g.host.built)
	}
	asked := g.host.askedBuilds()
	if len(asked) != 1 || asked[0].URL != "https://github.com/example-org/shop-web.git" || asked[0].Key != "k1" || len(asked[0].Patches) != 1 {
		t.Fatalf("the host was asked %+v, want one build of k1 from the repository's clone URL with its patch", asked)
	}
}

func TestAFailedWarmBuildAnswersWithTheSetupsLastLines(t *testing.T) {
	g := newRig(t)
	g.host.failBuild = "make: *** [setup] Error 1"
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), nil); err == nil || !strings.Contains(err.Error(), g.host.failBuild) {
		t.Fatalf("the build answered %v, want the setup's last lines", err)
	}
}

func TestAWarmBuildWhoseCheckoutFoundTheMirrorBrokenRemovesItBuiltOrNot(t *testing.T) {
	for _, failed := range []string{"", "the setup broke"} {
		g := newRig(t)
		g.host.builtGitCache = domain.NewGitCacheBroken("the checkout fetched 82 MB from the forge although the mirror was there")
		g.host.failBuild = failed
		s, stop := g.startFake()
		err := call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), nil)
		stop()
		if (err == nil) != (failed == "") {
			t.Fatalf("the build with failure %q answered %v", failed, err)
		}
		if got := g.host.removedMirrors(); len(got) != 1 || !slices.Equal(got[0], []domain.Repo{shopRepo}) {
			t.Errorf("with failure %q the host was asked to remove %v, want the shop-web mirror once", failed, got)
		}
	}
}

func TestAWarmBuildThatUsedTheMirrorWellKeepsIt(t *testing.T) {
	g := newRig(t)
	g.host.builtGitCache = fakeHit()
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), nil); err != nil {
		t.Fatal(err)
	}
	if got := g.host.removedMirrors(); len(got) != 0 {
		t.Errorf("the host was asked to remove %v", got)
	}
}
