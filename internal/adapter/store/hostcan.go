package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// canOf reads the stored facts. A row with none, or facts this build cannot read, has none, which the page words as a
// runner that reports nothing.
func canOf(raw []byte) *domain.HostFacts {
	if raw == nil {
		return nil
	}
	var f domain.HostFacts
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil
	}
	return &f
}

// NoteCan stores what the host's runner said of it at its link, or clears it for nil, and says whether link gen still
// holds the host. A link that lost it writes nothing.
func (s *Store) NoteCan(ctx context.Context, id domain.RunnerID, gen int64, facts *domain.HostFacts) (bool, error) {
	var doc any
	if facts != nil {
		b, err := json.Marshal(facts)
		if err != nil {
			return false, fmt.Errorf("note host can: %w", err)
		}
		doc = b
	}
	n, err := s.exec(ctx, "note host can", "UPDATE machines SET can = $3 WHERE id = $1 AND link_gen = $2 AND revoked_at IS NULL", string(id), gen, doc)
	return n == 1, err
}
