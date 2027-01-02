package tasktest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func newestCommand(a, b domain.BoxCommand) int {
	return cmp.Or(b.StartedAt.Compare(a.StartedAt), cmp.Compare(b.N, a.N))
}

// StartBoxCommand keeps c as the box_commands table does.
func (m *Memory) StartBoxCommand(_ context.Context, key domain.TaskID, c domain.BoxCommand) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.ContainsFunc(m.boxes, func(b domain.Box) bool { return b.Key == key }) {
		return fmt.Errorf("keep a command of %s: %w", key, domain.ErrNotFound)
	}
	c.Phase, c.Code, c.EndedAt = domain.CommandRunning, 0, time.Time{}
	kept := slices.DeleteFunc(slices.Clone(m.commands[key]), func(o domain.BoxCommand) bool { return o.N == c.N })
	kept = append(kept, c)
	slices.SortFunc(kept, newestCommand)
	i := 0
	kept = slices.DeleteFunc(kept, func(o domain.BoxCommand) bool {
		i++
		return i > domain.KeptBoxCommands && o.Phase != domain.CommandRunning
	})
	if m.commands == nil {
		m.commands = map[domain.TaskID][]domain.BoxCommand{}
	}
	m.commands[key] = kept
	return nil
}

func (m *Memory) EndBoxCommand(_ context.Context, e domain.BoxExec, phase domain.CommandPhase, code int, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.commands[e.Key] {
		if c.N == e.N && c.Phase == domain.CommandRunning {
			c.Phase, c.Code, c.EndedAt = phase, code, at
			m.commands[e.Key][i] = c
		}
	}
	return nil
}

func (m *Memory) BoxCommands(_ context.Context, key domain.TaskID) ([]domain.BoxCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.commands[key]), nil
}

func (m *Memory) BoxesUsed(_ context.Context, since time.Time) (map[domain.TaskID]domain.BoxCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[domain.TaskID]domain.BoxCommand{}
	for key, cs := range m.commands {
		for _, c := range cs {
			had, ok := out[key]
			runs := c.Phase == domain.CommandRunning
			if (runs || !c.EndedAt.Before(since)) && (!ok || runs && had.Phase != domain.CommandRunning) {
				out[key] = c
			}
		}
	}
	return out, nil
}

func (m *Memory) UnendedBoxCommands(_ context.Context, host domain.RunnerID, before time.Time) ([]domain.BoxExec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.BoxExec
	for _, b := range m.boxes {
		for _, c := range slices.Backward(m.commands[b.Key]) {
			if b.Host == host && b.State == domain.HeldBoxRunning && c.Phase == domain.CommandRunning && c.StartedAt.Before(before) {
				out = append(out, domain.BoxExec{Key: b.Key, N: c.N})
			}
		}
	}
	return out, nil
}
