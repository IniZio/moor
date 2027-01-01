package web

import (
	"context"
	"log/slog"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// boxHostReach is a row for each host the Box of key's own lines let it reach. A document that will not read costs the
// page its rows and no more.
func (s *server) boxHostReach(ctx context.Context, key domain.TaskID) []reachRow {
	if s.deps.BoxLines == nil {
		return nil
	}
	hosts, err := s.deps.BoxLines.BoxHosts(ctx, key)
	if err != nil {
		slog.WarnContext(ctx, "read the hosts of the Box's lines", "box", key, "err", err)
		return nil
	}
	rows := make([]reachRow, len(hosts))
	for i, h := range hosts {
		rows[i] = reachRow{What: h.Host.String(), From: "this Box"}
		if !h.Alone() {
			rows[i].What += " · " + entriesOf(h)
		}
	}
	return rows
}

func entriesOf(h domain.HostAllow) string {
	parts := make([]string, len(h.Allow))
	for i, e := range h.Allow {
		parts[i] = e.String()
	}
	return strings.Join(parts, ", ")
}
