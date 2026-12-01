package proxy

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// SiblingAddrs are the addresses a task's Boxes take on the inner network: the main Box's, then the next ones, as many
// as a task may have. It is nil when main is unset.
func SiblingAddrs(main netip.Addr) []netip.Addr {
	if !main.IsValid() {
		return nil
	}
	out := make([]netip.Addr, 0, domain.MaxBoxes)
	for a := main; len(out) < domain.MaxBoxes && a.IsValid(); a = a.Next() {
		out = append(out, a)
	}
	return out
}

func defaultLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host) //nolint:wrapcheck // the caller only asks whether it resolved
}

// sibling is true when host is a single label that resolves only to addresses of the task's own Boxes. The Box proxy
// sits on the inner network, so Docker's DNS answers it for a Box's name, and no rule names a Box. A name that does not
// resolve there, or resolves anywhere else, is for the policy to judge.
func (p *Proxy) sibling(ctx context.Context, host string) bool {
	if len(p.cfg.Siblings) == 0 || host == "" || strings.ContainsAny(host, ".:") {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	lookup := p.cfg.Lookup
	if lookup == nil {
		lookup = defaultLookup
	}
	addrs, err := lookup(ctx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !slices.Contains(p.cfg.Siblings, a.Unmap()) {
			return false
		}
	}
	return true
}
