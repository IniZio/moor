package inbound

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// lineChanges are the tasks whose chat thread line the task service of one transaction changed. The service runs
// no watcher inside the transaction, as a thread's line may not be edited before it commits, so the route keeps
// them, and its commit path shows them.
type lineChanges struct{ tasks []domain.Task }

// note keeps t, the task as saved, in place of an older one of the same id.
func (l *lineChanges) note(_ context.Context, t domain.Task) {
	for i := range l.tasks {
		if l.tasks[i].ID == t.ID {
			l.tasks[i] = t
			return
		}
	}
	l.tasks = append(l.tasks, t)
}

// taskOn is the task service on tx, whose changes of a task's line are kept in lines. A route builds each task service
// of its transaction here, and hands lines to its commit path.
func (s *Service) taskOn(tx Tx, lines *lineChanges) *task.Service {
	svc := task.New(tx, s.d.Clock, s.d.Config)
	svc.NotifyLine(lines.note)
	return svc
}

// showLines shows each task whose line a committed route changed, where its chat thread says it.
func (s *Service) showLines(ctx context.Context, tasks []domain.Task) {
	if s.d.Line == nil {
		return
	}
	for _, t := range tasks {
		s.d.Line(ctx, t)
	}
}
