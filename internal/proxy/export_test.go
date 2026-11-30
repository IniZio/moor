package proxy

import (
	"context"
	"net"
)

// ForgeAt sends every upstream connection of p to addr, so a test server stands in for a forge's real host.
func ForgeAt(p *Proxy, addr string) {
	p.gp.Tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}
