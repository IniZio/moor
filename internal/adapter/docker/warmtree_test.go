package docker

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWarmStateBuiltInARepositorysTreeStartsABoxWhoseCheckoutLandsBesideWhatSetupMade(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	url, host, head, _ := gitSource(t)
	portal, _ := fakePortal(t, host)
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	key := domain.WarmInputs{Repo: shop, Dir: domain.LayoutPerRepo.Dir(shop), Setup: "sh setup.sh", Box: "sha256:fixture"}.Key()
	dropWarm(t, d, key)
	tree := Checkout{URL: url, Host: host, Commit: head, Dir: domain.LayoutPerRepo.Dir(shop)}
	b := WarmBuild{Key: key, Task: "wbt", Checkout: tree, Setup: `sh setup.sh && pwd > "$HOME/.cache/warm-tree"`, Portal: portal, BoxToken: "box.t"}
	ws, err := d.BuildWarm(context.Background(), b)
	if err != nil || ws.Key != key || ws.Commit != head || label(t, "image", ws.Image, labelWarm) != key {
		t.Fatalf("the build gave %+v, %v, want the state of key %s at %s", ws, err, key, head)
	}
	box := upWarm(t, d, portal, "wt1", ws)
	if got := sh(t, "docker", "exec", box, "cat", "/home/rootless/.cache/warm-tree", "/home/rootless/.cache/warm-tool"); got != "/workspace/shop-web\nbuilt" {
		t.Fatalf("a Box from the warm state reads %q, want setup to have run in /workspace/shop-web", got)
	}
	if _, err := d.Checkout(context.Background(), "wt1", domain.MainBox, tree); err != nil {
		t.Fatalf("check out into the Box's tree: %v", err)
	}
	if got := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "git", "-C", "/workspace/shop-web", "rev-parse", "HEAD"); got != head {
		t.Fatalf("the Box's /workspace/shop-web is at %q, want %s", got, head)
	}
}
