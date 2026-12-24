package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// HomeTries starts a Try at a home ref and reads one back with what its tasks spent.
type HomeTries interface {
	StartTry(ctx context.Context, in domain.TryStart, by domain.Person, sight domain.Sight) (domain.TryID, error)
	LoadTry(ctx context.Context, id domain.TryID) (domain.HomeTry, error)
	Usages(ctx context.Context, ids []domain.TaskID) (map[domain.TaskID]domain.Usage, error)
	// TasksOfArm lists the tasks of the arm run, oldest first; StateRows lists the state rows of each of ids.
	TasksOfArm(ctx context.Context, armRun domain.TaskID) ([]domain.Task, error)
	StateRows(ctx context.Context, ids []domain.TaskID) (map[domain.TaskID][]domain.EventRow, error)
	// ArmMade is what the arm run made, in every repository of its copies and in the proposals of all its tasks.
	ArmMade(ctx context.Context, armRun domain.TaskID) (domain.ArmMade, error)
	// TryOfArm is the Try that measured the arm run, with the arm and the case; it is false when none did.
	TryOfArm(ctx context.Context, armRun domain.TaskID) (domain.ArmOfTry, bool, error)
}
