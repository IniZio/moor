package web

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// armReads is what the rows of a Try read once for all the tasks of its arms: the tasks of each arm by its first task,
// and the usage and the state rows of every one of them.
type armReads struct {
	arms   map[domain.TaskID][]domain.Task
	usage  map[domain.TaskID]domain.Usage
	states map[domain.TaskID][]domain.EventRow
}

// readArms reads the tasks of each arm of the Try, then the usage and the state rows of all of them in one read each.
// State rows are read by kind, so a task with many other rows still gives all of its state rows.
func (s *server) readArms(ctx context.Context, t domain.HomeTry) (armReads, error) {
	reads := armReads{arms: map[domain.TaskID][]domain.Task{}}
	var ids []domain.TaskID
	for _, tt := range t.Tasks {
		arm, err := s.deps.HomeTries.TasksOfArm(ctx, tt.Task)
		if err != nil {
			return reads, fmt.Errorf("try arm of %s: %w", tt.Task, err)
		}
		reads.arms[tt.Task] = arm
		ids = append(ids, tt.Task)
		for _, a := range arm {
			ids = append(ids, a.ID)
		}
	}
	var err error
	if reads.usage, err = s.deps.HomeTries.Usages(ctx, ids); err != nil {
		return reads, fmt.Errorf("try usage: %w", err)
	}
	if reads.states, err = s.deps.HomeTries.StateRows(ctx, ids); err != nil {
		return reads, fmt.Errorf("try state rows: %w", err)
	}
	return reads, nil
}

// armMade reads what the arm of a task made, nil when no Try measured the task: such an arm kept none of it.
func (s *server) armMade(ctx context.Context, first domain.Task) (*domain.ArmMade, error) {
	var made *domain.ArmMade
	if first.Measured() {
		m, err := s.deps.HomeTries.ArmMade(ctx, first.ID)
		if err != nil {
			return nil, wrapRead("what the arm made", first.ID, err)
		}
		made = &m
	}
	return made, nil
}

// sumUsage adds the usage of the tasks that have one, with the model of first. It is nil when none has.
func sumUsage(tasks []domain.Task, first domain.TaskID, usage map[domain.TaskID]domain.Usage) *domain.Usage {
	var sum domain.Usage
	found := false
	for _, t := range tasks {
		if u, ok := usage[t.ID]; ok {
			sum.Steps += u.Steps
			sum.Tokens += u.Tokens
			found = true
		}
	}
	if !found {
		return nil
	}
	sum.Model = usage[first].Model
	return &sum
}

// armMinutes is the minutes the tasks of an arm worked, each from its start to its end less what it waited for the tasks
// it started, and -1 while any of them has not ended.
func armMinutes(tasks []domain.Task, states map[domain.TaskID][]domain.EventRow) float64 {
	var total time.Duration
	for _, t := range tasks {
		d, ended := domain.Worked(states[t.ID], t.CreatedAt, t.EndedAt)
		if !ended {
			return -1
		}
		total += d
	}
	return total.Minutes()
}
