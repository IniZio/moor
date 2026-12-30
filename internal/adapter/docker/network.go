package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

const (
	netInner  = "inner"
	netDesk   = "desknet"
	netEgress = "egress"
)

// layout is what the parts of a task are wired with. It is read back from the task's networks, so
// a part recreated later, or by another adapter instance, gets the same addresses and passwords.
type layout struct {
	spec     Spec
	inner    netip.Prefix
	boxPass  string
	deskPass string
	// boxIP is the inner address of the Box the spec names, set just before that Box is created.
	boxIP string
	// boxMemory is the bytes of memory that Box may use, set with boxIP.
	boxMemory int64
	// golden is the golden volume that Box mounts for the image layers its Docker data links to, empty for none.
	golden string
}

func (l layout) innerIP(host byte) string {
	a := l.inner.Addr().As4()
	a[3] = host
	return netip.AddrFrom4(a).String()
}

func (d *Docker) ensureNetworks(ctx context.Context, s Spec) (layout, error) {
	have, err := d.taskObjects(ctx, "network", s.Key.Task)
	if err != nil {
		return layout{}, err
	}
	byName := map[string]inspected{}
	for _, n := range have {
		byName[n.Name] = n
	}
	l := layout{spec: s}
	for _, role := range s.networks() {
		n, ok := byName[d.name(s.Key.Task, role)]
		if !ok {
			if n, err = d.createNetwork(ctx, s.Key, role); err != nil {
				return layout{}, err
			}
		}
		if err := l.read(role, n); err != nil {
			return layout{}, err
		}
	}
	return l, nil
}

// networks are the roles of the networks s makes. A launch in a held Box makes no inner one: its desk joins the Box's.
func (s Spec) networks() []string {
	if s.In != "" {
		return []string{netDesk, netEgress}
	}
	return []string{netInner, netDesk, netEgress}
}

func (l *layout) read(role string, n inspected) error {
	switch role {
	case netInner:
		l.boxPass = n.Labels[labelPass]
		if len(n.IPAM.Config) == 0 {
			return errors.New("docker: the inner network has no subnet")
		}
		p, err := netip.ParsePrefix(n.IPAM.Config[0].Subnet)
		if err != nil {
			return fmt.Errorf("docker: inner subnet: %w", err)
		}
		l.inner = p
	case netDesk:
		l.deskPass = n.Labels[labelPass]
	}
	return nil
}

func (d *Docker) createNetwork(ctx context.Context, k Key, role string) (inspected, error) {
	name := d.name(k.Task, role)
	args := append([]string{"network", "create", "-o", "com.docker.network.driver.mtu=1280"}, d.labels(k, "net-"+role)...)
	if role != netEgress {
		pass, err := password()
		if err != nil {
			return inspected{}, err
		}
		args = append(args, "--internal", "--label", labelPass+"="+pass)
	}
	if err := d.createIn(ctx, args, name, role == netInner); err != nil {
		return inspected{}, err
	}
	got, err := d.inspect(ctx, "network", []string{name})
	if err != nil {
		return inspected{}, err
	}
	return got[0], nil
}

// Every task network takes its subnet from moor's own pools: Docker's default pools (172.17-31/16 and
// 192.168/16) hold about 30 networks, which held tasks and the host's compose stacks use up. The Box's own
// Docker uses 10.231/16 and local dev stacks 10.214/16. innerPool gives each inner a /24; sidePool gives
// desknet and egress a /28 each, as each holds two containers.
var (
	innerPool = netip.MustParsePrefix("10.213.0.0/16")
	sidePool  = netip.MustParsePrefix("10.212.0.0/16")
)

// createIn takes the first free subnet of the network's pool. On inner, the Box and its proxies sit at
// fixed addresses in the lower half because containers inside the Box cannot resolve names. Docker refuses
// a subnet that overlaps a network of the host, so the loop asks Docker rather than reading every network
// itself: another process's networks come and go between a list and an inspect.
func (d *Docker) createIn(ctx context.Context, args []string, name string, inner bool) error {
	pool, bits := sidePool, 28
	if inner {
		pool, bits = innerPool, 24
	}
	start := pool.Addr().As4()
	base := uint32(start[0])<<24 | uint32(start[1])<<16 | uint32(start[2])<<8 | uint32(start[3])
	for i := range uint32(1) << (bits - pool.Bits()) {
		at := func(off uint32) netip.Addr {
			v := base + i<<(32-bits) + off
			return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
		}
		a := append(args[:len(args):len(args)], "--subnet", netip.PrefixFrom(at(0), bits).String())
		if inner {
			a = append(a, "--ip-range", netip.PrefixFrom(at(128), 25).String())
		}
		_, err := d.run(ctx, append(a, name)...)
		if err == nil || !strings.Contains(err.Error(), "overlap") {
			return err
		}
	}
	return errors.New("docker: no free subnet left in " + pool.String())
}

func password() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("docker: proxy password: %w", err)
	}
	return hex.EncodeToString(b), nil
}
