package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const boxCommandCols = "c.n, c.person, c.client, c.task_id, c.command, c.phase, c.code, c.started_at, c.ended_at"

// boxCommandTo is where boxCommandCols scan to, and what finishes c once they did.
func boxCommandTo(c *domain.BoxCommand) ([]any, func()) {
	var ended *time.Time
	return []any{&c.N, &c.By, &c.Client, &c.Task, &c.Command, &c.Phase, &c.Code, &c.StartedAt, &ended}, func() {
		c.StartedAt = c.StartedAt.UTC()
		c.EndedAt = time.Time{}
		if ended != nil {
			c.EndedAt = ended.UTC()
		}
	}
}

// StartBoxCommand keeps c as running in the held Box of key, in place of an older command of its number, and drops the
// Box's oldest ended ones past domain.KeptBoxCommands.
func (s *Store) StartBoxCommand(ctx context.Context, key domain.TaskID, c domain.BoxCommand) error {
	id, ok := domain.HeldBoxID(key)
	if !ok {
		return fmt.Errorf("keep a command of %s: %w", key, domain.ErrNotFound)
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { //nolint:wrapcheck // each step names the Box
		if _, err := tx.Exec(ctx, `INSERT INTO box_commands (box_id, n, person, client, task_id, command, started_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (box_id, n) DO UPDATE SET person = EXCLUDED.person, client = EXCLUDED.client, task_id = EXCLUDED.task_id,
				command = EXCLUDED.command, started_at = EXCLUDED.started_at, phase = 'running', code = 0, ended_at = NULL`,
			id, c.N, string(c.By), c.Client, string(c.Task), c.Command, c.StartedAt); err != nil {
			return fmt.Errorf("keep a command of %s: %w", key, err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM box_commands WHERE box_id = $1 AND phase <> 'running'
			AND n NOT IN (SELECT n FROM box_commands WHERE box_id = $1 ORDER BY started_at DESC, n DESC LIMIT $2)`, id, domain.KeptBoxCommands); err != nil {
			return fmt.Errorf("drop old commands of %s: %w", key, err)
		}
		return nil
	})
}

// EndBoxCommand records how exec e ended, while it runs: an end that stands, or an exec not kept, changes nothing.
func (s *Store) EndBoxCommand(ctx context.Context, e domain.BoxExec, phase domain.CommandPhase, code int, at time.Time) error {
	id, _ := domain.HeldBoxID(e.Key)
	_, err := s.exec(ctx, "end a box command", "UPDATE box_commands SET phase = $3, code = $4, ended_at = $5 WHERE box_id = $1 AND n = $2 AND phase = 'running'",
		id, e.N, string(phase), code, at)
	return err
}

// BoxCommands lists the kept commands of the held Box of key, newest first.
func (s *Store) BoxCommands(ctx context.Context, key domain.TaskID) ([]domain.BoxCommand, error) {
	id, _ := domain.HeldBoxID(key)
	rows, err := s.db.Query(ctx, "SELECT "+boxCommandCols+" FROM box_commands c WHERE c.box_id = $1 ORDER BY c.started_at DESC, c.n DESC", id)
	if err != nil {
		return nil, fmt.Errorf("commands of %s: %w", key, err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.BoxCommand, error) {
		var c domain.BoxCommand
		to, done := boxCommandTo(&c)
		err := row.Scan(to...)
		done()
		return c, err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return nil, fmt.Errorf("commands of %s: %w", key, err)
	}
	return out, nil
}

// BoxesUsed gives, for each held Box with a command that runs or ended at since or later, the newest such command, one
// that runs first.
func (s *Store) BoxesUsed(ctx context.Context, since time.Time) (map[domain.TaskID]domain.BoxCommand, error) {
	rows, err := s.db.Query(ctx, "SELECT DISTINCT ON (c.box_id) b.key, "+boxCommandCols+` FROM box_commands c JOIN boxes b ON b.id = c.box_id
		WHERE c.phase = 'running' OR c.ended_at >= $1 ORDER BY c.box_id, (c.phase = 'running') DESC, c.started_at DESC, c.n DESC`, since)
	if err != nil {
		return nil, fmt.Errorf("boxes in use: %w", err)
	}
	out := map[domain.TaskID]domain.BoxCommand{}
	var key domain.TaskID
	var c domain.BoxCommand
	to, done := boxCommandTo(&c)
	if _, err := pgx.ForEachRow(rows, append([]any{&key}, to...), func() error {
		done()
		out[key] = c
		return nil
	}); err != nil {
		return nil, fmt.Errorf("boxes in use: %w", err)
	}
	return out, nil
}

// UnendedBoxCommands lists the commands that started before before and read as running in the running Boxes on host.
func (s *Store) UnendedBoxCommands(ctx context.Context, host domain.RunnerID, before time.Time) ([]domain.BoxExec, error) {
	rows, err := s.db.Query(ctx, `SELECT b.key, c.n FROM box_commands c JOIN boxes b ON b.id = c.box_id
		WHERE b.machine_id = $1 AND b.state = 'running' AND c.phase = 'running' AND c.started_at < $2 ORDER BY c.started_at, c.n`, string(host), before)
	if err != nil {
		return nil, fmt.Errorf("running box commands on %s: %w", host, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.BoxExec])
	if err != nil {
		return nil, fmt.Errorf("running box commands on %s: %w", host, err)
	}
	return out, nil
}
