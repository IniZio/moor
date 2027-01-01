package tasktest

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// NameTask names or renames a task of the session through the same rules as the database store.
func (m *Memory) NameTask(_ context.Context, session domain.TaskID, number int, title, ask string, at time.Time) (domain.NamedTask, error) {
	return m.changeNamed(session, number, number == 0, func(cur domain.NamedTask) (domain.NamedTask, error) { return cur.Named(title, ask, at) })
}

func (m *Memory) FinishNamedTask(_ context.Context, session domain.TaskID, number int, result, output string, at time.Time) (domain.NamedTask, error) {
	return m.changeNamed(session, number, false, func(cur domain.NamedTask) (domain.NamedTask, error) { return cur.Finished(result, output, at) })
}

func (m *Memory) changeNamed(session domain.TaskID, number int, create bool, change func(domain.NamedTask) (domain.NamedTask, error)) (domain.NamedTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.named[session]
	if number == 0 && create {
		number = len(list) + 1
	}
	i := slices.IndexFunc(list, func(n domain.NamedTask) bool { return n.Number == number })
	cur := domain.NamedTask{Session: session, Number: number}
	if i >= 0 {
		cur = list[i]
	} else if !create {
		return domain.NamedTask{}, fmt.Errorf("task %d of %s: %w", number, session, domain.ErrNotFound)
	}
	next, err := change(cur)
	if err != nil {
		return domain.NamedTask{}, err
	}
	if i >= 0 {
		list[i] = next
		return next, nil
	}
	if m.named == nil {
		m.named = make(map[domain.TaskID][]domain.NamedTask)
	}
	m.named[session] = append(list, next)
	return next, nil
}

func (m *Memory) NamedTasks(_ context.Context, session domain.TaskID) ([]domain.NamedTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.named[session]), nil
}
