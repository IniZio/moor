package proxy

import (
	"context"
	"net"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// ForgeAt sends every upstream connection of p to addr, so a test server stands in for a forge's real host.
func ForgeAt(p *Proxy, addr string) {
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	p.gp.Tr.DialContext, p.http2.DialContext = dial, dial
}

// CopyStoreOf is the store p opens the copy of repo with: the portal's copy routes.
func CopyStoreOf(p *Proxy, repo domain.Repo) CopyStore { return p.copies(repo) }

// SetShadowLimit sets the longest a seed of p's shadow may take, before its first request.
func SetShadowLimit(p *Proxy, d time.Duration) { p.shadow.limit = d }
