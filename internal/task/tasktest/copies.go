package tasktest

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

type copyID struct {
	arm  domain.TaskID
	repo string
}

// LoadCopy is the stored copy of the repository of the arm run, and whether its version is above after.
func (m *Memory) LoadCopy(_ context.Context, arm domain.TaskID, repo domain.Repo, after int64) (domain.CopySaved, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.copies[copyID{arm, repo.Key()}]
	if c.Version <= after {
		return domain.CopySaved{Version: c.Version}, false, nil
	}
	return cloneCopy(c), true, nil
}

// SaveCopy stores c as the next version when the stored one is read, as the database store does.
func (m *Memory) SaveCopy(_ context.Context, arm domain.TaskID, repo domain.Repo, read int64, c domain.CopySaved) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := copyID{arm, repo.Key()}
	kept := m.copies[id]
	switch {
	case kept.Version != read:
		return 0, &domain.CopyMovedError{Stored: kept.Version}
	case kept.Version > 0 && !c.Made.Covers(kept.Made):
		return 0, fmt.Errorf("the copy of %s for arm run %s: %w", repo, arm, domain.ErrShadowShrinks)
	}
	next := cloneCopy(c)
	next.Version = kept.Version + 1
	if kept.Seeded != nil {
		next.Seeded = kept.Seeded
	}
	if m.copies == nil {
		m.copies = make(map[copyID]domain.CopySaved)
	}
	m.copies[id] = next
	return next.Version, nil
}

func cloneCopy(c domain.CopySaved) domain.CopySaved {
	if c.Seeded != nil {
		seed := *c.Seeded
		seed.Refs = make(map[string]domain.Commit, len(c.Seeded.Refs))
		for k, v := range c.Seeded.Refs {
			seed.Refs[k] = v
		}
		c.Seeded = &seed
	}
	c.Bundle = append([]byte(nil), c.Bundle...)
	if len(c.Bundle) == 0 {
		c.Bundle = nil
	}
	return c
}
