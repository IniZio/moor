package tasktest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// MakeBox keeps a new held Box, as the boxes table does: an owner holds a name once, a deleted Box's name not at all.
func (m *Memory) MakeBox(_ context.Context, b domain.Box) (domain.Box, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.ContainsFunc(m.boxes, func(o domain.Box) bool {
		return o.Owner == b.Owner && o.Name == b.Name && o.State != domain.HeldBoxDeleted
	}) {
		return domain.Box{}, fmt.Errorf("box %s of %s: %w", b.Name, b.Owner, domain.ErrExists)
	}
	m.nextBox++
	b.ID, b.Key = m.nextBox, domain.HeldBoxKey(m.nextBox)
	m.boxes = append(m.boxes, b)
	return b, nil
}

func (m *Memory) boxWhere(match func(domain.Box) bool) (domain.Box, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.boxes, match); i >= 0 {
		return m.boxes[i], nil
	}
	return domain.Box{}, fmt.Errorf("box: %w", domain.ErrNotFound)
}

func (m *Memory) BoxByKey(_ context.Context, key domain.TaskID) (domain.Box, error) {
	return m.boxWhere(func(b domain.Box) bool { return b.Key == key })
}

func (m *Memory) BoxNamed(_ context.Context, owner domain.Person, name domain.BoxName) (domain.Box, error) {
	named := m.boxesWhere(func(b domain.Box) bool { return b.Owner == owner && b.Name == name }, func(a, b domain.Box) int {
		return cmp.Or(cmp.Compare(gone(a), gone(b)), cmp.Compare(b.ID, a.ID))
	})
	if len(named) == 0 {
		return domain.Box{}, fmt.Errorf("box: %w", domain.ErrNotFound)
	}
	return named[0], nil
}

func gone(b domain.Box) int {
	if b.State == domain.HeldBoxDeleted {
		return 1
	}
	return 0
}

func (m *Memory) boxesWhere(keep func(domain.Box) bool, order func(a, b domain.Box) int) []domain.Box {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.DeleteFunc(slices.Clone(m.boxes), func(b domain.Box) bool { return !keep(b) })
	slices.SortFunc(out, order)
	return out
}

func (m *Memory) Boxes(_ context.Context, owner domain.Person) ([]domain.Box, error) {
	return m.boxesWhere(func(b domain.Box) bool { return b.Owner == owner }, func(a, b domain.Box) int { return cmp.Compare(a.Name, b.Name) }), nil
}

func (m *Memory) BoxesOn(_ context.Context, host domain.RunnerID) ([]domain.Box, error) {
	return m.boxesWhere(func(b domain.Box) bool { return b.Host == host }, func(a, b domain.Box) int { return cmp.Compare(a.ID, b.ID) }), nil
}

func (m *Memory) changeBox(key domain.TaskID, change func(*domain.Box)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.boxes, func(b domain.Box) bool { return b.Key == key })
	if i < 0 {
		return fmt.Errorf("box %s: %w", key, domain.ErrNotFound)
	}
	change(&m.boxes[i])
	return nil
}

func (m *Memory) SetBoxState(_ context.Context, key domain.TaskID, host domain.RunnerID, state domain.HeldBoxState, at time.Time) error {
	return m.changeBox(key, func(b *domain.Box) { b.Host, b.State, b.ChangedAt = host, state, at })
}

func (m *Memory) ClaimBox(_ context.Context, key, task domain.TaskID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.boxes, func(b domain.Box) bool {
		return b.Key == key && task != "" && b.Task == "" && (b.State == domain.HeldBoxRunning || b.State == domain.HeldBoxAsleep)
	})
	if i < 0 {
		return fmt.Errorf("claim box %s for task %s: %w", key, task, domain.ErrNotFound)
	}
	m.boxes[i].Task, m.boxes[i].ChangedAt = task, at
	m.boxes[i].Holds++
	return nil
}

func (m *Memory) FreeBox(_ context.Context, key, task domain.TaskID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.boxes, func(b domain.Box) bool { return b.Key == key && task != "" && b.Task == task })
	if i < 0 {
		return fmt.Errorf("free box %s from task %s: %w", key, task, domain.ErrNotFound)
	}
	m.boxes[i].Task, m.boxes[i].ChangedAt = "", at
	if at.After(m.boxes[i].UsedAt) {
		m.boxes[i].UsedAt = at
	}
	m.boxes[i].Holds++
	return nil
}

func (m *Memory) NoteBoxUse(_ context.Context, key domain.TaskID, at time.Time) error {
	return m.changeBox(key, func(b *domain.Box) {
		if at.After(b.UsedAt) {
			b.UsedAt = at
		}
	})
}

func (m *Memory) NoteHeldBox(_ context.Context, key domain.TaskID, host domain.RunnerID, phase string, n domain.BoxNote) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.boxes, func(b domain.Box) bool { return b.Key == key && b.Host == host })
	if i < 0 {
		return fmt.Errorf("box %s on %s: %w", key, host, domain.ErrNotFound)
	}
	if !n.At.After(m.boxes[i].Notes[phase].At) {
		return nil
	}
	notes := map[string]domain.BoxNote{phase: n}
	for p, old := range m.boxes[i].Notes {
		if p != phase {
			notes[p] = old
		}
	}
	m.boxes[i].Notes = notes
	return nil
}

func (m *Memory) DeleteBox(_ context.Context, key domain.TaskID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.boxes)
	if m.boxes = slices.DeleteFunc(m.boxes, func(b domain.Box) bool { return b.Key == key }); len(m.boxes) == n {
		return fmt.Errorf("box %s: %w", key, domain.ErrNotFound)
	}
	for id, t := range m.tasks {
		if t.InBox == key {
			t.InBox = ""
			m.tasks[id] = t
		}
	}
	return nil
}

func (m *Memory) MoveBox(_ context.Context, key domain.TaskID, from, to domain.HeldBoxState, reason string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.boxes, func(b domain.Box) bool { return b.Key == key && b.State == from })
	if i < 0 {
		return fmt.Errorf("box %s %s: %w", key, from, domain.ErrNotFound)
	}
	m.boxes[i].State, m.boxes[i].Reason, m.boxes[i].ChangedAt = to, reason, at
	return nil
}

func (m *Memory) AllBoxes(context.Context) ([]domain.Box, error) {
	return m.boxesWhere(func(domain.Box) bool { return true }, func(a, b domain.Box) int {
		return cmp.Or(cmp.Compare(a.Owner, b.Owner), cmp.Compare(a.Name, b.Name))
	}), nil
}

func (m *Memory) QueuedIn(_ context.Context, host domain.RunnerID) ([]domain.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Task
	for _, t := range m.tasks {
		if t.State == domain.Queued && slices.ContainsFunc(m.boxes, func(b domain.Box) bool { return b.Key == t.InBox && b.Host == host }) {
			out = append(out, clone(t))
		}
	}
	slices.SortFunc(out, func(a, b domain.Task) int { return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), compareID(a.ID, b.ID)) })
	return out, nil
}
