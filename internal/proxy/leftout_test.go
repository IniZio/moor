package proxy_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAFetchOfASubmoduleTheReadSetLeftOutIsStillRefusedAndMarked(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := localhost(g.plain)
	p := readPolicy(1, host)
	p.LeftOut = []wire.Repo{{Host: "github.com", Path: "throwtheswitch/unity"}}
	g.portal.set(p)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	for _, c := range []struct{ path, mark string }{
		{"/ThrowTheSwitch/Unity.git/info/refs?service=git-upload-pack", "public submodule"},
		{"/example-org/lib.git/info/refs?service=git-upload-pack", ""},
	} {
		resp, body := do(t, g.client, "GET", "http://"+host+c.path, nil)
		if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || resp.Header.Get(domain.LeftOutHeader) != c.mark {
			t.Errorf("GET %s: %s %q %s, want 403 forge_not_granted marked %q", c.path, resp.Status, resp.Header.Get(domain.LeftOutHeader), body, c.mark)
		}
	}
}
