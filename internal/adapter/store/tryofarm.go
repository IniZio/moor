package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// TryOfArm is the Try that holds the task whose id is armRun, with the arm and the case the task ran. It is false when
// no Try holds that task.
func (s *Store) TryOfArm(ctx context.Context, armRun domain.TaskID) (domain.ArmOfTry, bool, error) {
	var of domain.ArmOfTry
	err := s.db.QueryRow(ctx, "SELECT try_id, arm, case_input FROM try_tasks WHERE task_id = $1", string(armRun)).
		Scan(&of.Try, &of.Arm, &of.Case)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ArmOfTry{}, false, nil
	}
	if err != nil {
		return domain.ArmOfTry{}, false, fmt.Errorf("try of arm %s: %w", armRun, err)
	}
	return of, true, nil
}
