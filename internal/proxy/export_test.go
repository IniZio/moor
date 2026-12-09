package proxy

import (
	"context"
	"net"
	"time"
)

// ForgeAt sends every upstream connection of p to addr, so a test server stands in for a forge's real host.
func ForgeAt(p *Proxy, addr string) {
	p.gp.Tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

// SetShadowLimit sets the longest a seed of p's shadow may take, before its first request.
func SetShadowLimit(p *Proxy, d time.Duration) { p.shadow.limit = d }
