package tasktest

import (
	"context"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// KeepProposal keeps p once for its task and key, as the database store does, and gives the one kept.
func (m *Memory) KeepProposal(_ context.Context, p domain.KeptProposal) (domain.KeptProposal, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.kept[p.Task] {
		if k.Key == p.Key {
			return cloneKept(k), false, nil
		}
	}
	if m.kept == nil {
		m.kept = make(map[domain.TaskID][]domain.KeptProposal)
	}
	p.ID, p.Created = m.nextKept+1, time.Now().UTC().Truncate(time.Microsecond)
	m.nextKept = p.ID
	m.kept[p.Task] = append(m.kept[p.Task], cloneKept(p))
	return cloneKept(p), true, nil
}

// KeptProposals lists the proposals kept for the task, the first kept first.
func (m *Memory) KeptProposals(_ context.Context, id domain.TaskID) ([]domain.KeptProposal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.KeptProposal
	for _, k := range m.kept[id] {
		out = append(out, cloneKept(k))
	}
	return out, nil
}

func cloneKept(p domain.KeptProposal) domain.KeptProposal {
	p.Files = slices.Clone(p.Files)
	if p.Spec != nil {
		spec := *p.Spec
		p.Spec = &spec
	}
	return p
}
