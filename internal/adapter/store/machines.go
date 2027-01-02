package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// onMachine is the states in which a task is on its machine.
const onMachine = "('starting', 'running', 'waiting', 'delivering')"

// waitsForStarted is a task that waits for the tasks it started: on its machine, which must finish it, but holding no slot.
const waitsForStarted = "(t.state = 'waiting' AND t.awaits = '" + string(domain.AwaitsStarted) + "')"

// holdsNoSlot is a waiting task that is on its machine but holds no slot there, as domain.Task.HoldsNoSlot says.
const holdsNoSlot = "(t.state = 'waiting' AND t.awaits NOT IN ('" + string(domain.AwaitsPerson) + "', '" + string(domain.AwaitsIdle) + "'))"

// holdsSlot is the tasks on their machine that hold a slot there.
const holdsSlot = "t.state IN " + onMachine + " AND NOT " + holdsNoSlot

const selectMachine = `SELECT m.id, COALESCE(m.name, ''), m.enrolled_by, m.pubkey, m.build, m.link_gen, m.holder_addr,
	m.heard_at, m.draining_since, m.revoked_at, m.created_at, m.update_note, m.update_state, m.update_build, m.update_since, m.box_image, m.box_content, m.layout, m.join_expires_at, m.short_phase, m.short_detail,
	(SELECT count(*) FROM tasks t WHERE t.machine_id = m.id AND ` + holdsSlot + `),
	(SELECT count(*) FROM tasks t WHERE t.machine_id = m.id AND ` + holdsNoSlot + `),
	m.slots,
	m.room,
	m.can,
	m.slots_set,
	EXISTS (SELECT 1 FROM default_host d WHERE d.machine_id = m.id)
FROM machines m `

func scanMachine(row pgx.Row) (domain.Machine, error) {
	var m domain.Machine
	var heard, draining, revoked, since, joinBy *time.Time
	var room, can []byte
	err := row.Scan(&m.ID, &m.Name, &m.EnrolledBy, &m.PubKey, &m.Build, &m.LinkGen, &m.Holder,
		&heard, &draining, &revoked, &m.CreatedAt, &m.Update.Reason, &m.Update.State, &m.Update.Build, &since, &m.BoxImage, &m.BoxContent, &m.Layout, &joinBy, &m.Short.Phase, &m.Short.Detail, &m.Running, &m.Waiting, &m.Slots, &room, &can, &m.SlotsSet, &m.Default)
	if err != nil {
		return domain.Machine{}, fmt.Errorf("scan host: %w", err)
	}
	m.HeardAt, m.DrainingSince, m.RevokedAt, m.CreatedAt = utc(heard), utc(draining), utc(revoked), m.CreatedAt.UTC()
	m.Update.Since, m.JoinExpiresAt = utc(since), utc(joinBy)
	m.Room = roomOf(room)
	m.Can = canOf(can)
	return m, nil
}

func (s *Store) AddMachine(ctx context.Context, a domain.MachineAdd) error {
	_, err := s.db.Exec(ctx, "INSERT INTO machines (id, enrolled_by, join_hash, join_expires_at, created_at) VALUES ($1, $2, $3, $4, $5)",
		string(a.ID), string(a.EnrolledBy), a.JoinHash, a.JoinExpiresAt, a.CreatedAt)
	if err != nil {
		return exists(err, fmt.Sprintf("add host %s", a.ID))
	}
	return nil
}

// JoinMachine burns the token in the one statement that checks it, so of two joins with one token
// exactly one finds it.
func (s *Store) JoinMachine(ctx context.Context, j domain.MachineJoin) error {
	tag, err := s.db.Exec(ctx, `UPDATE machines SET name = $3, pubkey = $4, join_hash = NULL, join_expires_at = NULL
WHERE id = $1 AND join_hash = $2 AND join_expires_at > $5 AND revoked_at IS NULL`,
		string(j.ID), j.JoinHash, j.Name, j.PubKey, j.At)
	if err != nil {
		return exists(err, fmt.Sprintf("join host %s as %s", j.ID, j.Name))
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("join host %s: %w", j.ID, domain.ErrJoinRefused)
	}
	return nil
}

func (s *Store) Machines(ctx context.Context) ([]domain.Machine, error) {
	rows, err := s.db.Query(ctx, selectMachine+"ORDER BY m.created_at, m.id")
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Machine, error) { return scanMachine(r) })
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	return out, nil
}

func (s *Store) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	m, err := scanMachine(s.db.QueryRow(ctx, selectMachine+"WHERE m.id = $1", string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Machine{}, fmt.Errorf("host %s: %w", id, domain.ErrNotFound)
	}
	return m, err
}

func (s *Store) Linked(ctx context.Context, id domain.RunnerID, build, holder string, at time.Time) (int64, error) {
	var gen int64
	err := s.db.QueryRow(ctx, `UPDATE machines SET link_gen = link_gen + 1, build = $2, holder_addr = $3, heard_at = $4
WHERE id = $1 AND pubkey IS NOT NULL AND revoked_at IS NULL RETURNING link_gen`, string(id), build, holder, at).Scan(&gen)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, fmt.Errorf("link host %s: %w", id, domain.ErrUnknownRunner)
	case err != nil:
		return 0, fmt.Errorf("link host %s: %w", id, err)
	}
	return gen, nil
}

func (s *Store) Heard(ctx context.Context, id domain.RunnerID, gen int64, at time.Time) (bool, error) {
	n, err := s.exec(ctx, "heard host", "UPDATE machines SET heard_at = $3 WHERE id = $1 AND link_gen = $2 AND revoked_at IS NULL", string(id), gen, at)
	return n == 1, err
}

// NoteUpdate records where the last update the portal offered the machine stands, empty when none is due.
func (s *Store) NoteUpdate(ctx context.Context, id domain.RunnerID, u domain.MachineUpdate) error {
	var since *time.Time
	if !u.Since.IsZero() {
		since = &u.Since
	}
	_, err := s.exec(ctx, "note host update", "UPDATE machines SET update_note = $2, update_state = $3, update_build = $4, update_since = $5 WHERE id = $1",
		string(id), u.Reason, string(u.State), u.Build, since)
	return err
}

// NoteBox records the content the machine's runner gave for the Box image named, and says whether it changed.
func (s *Store) NoteBox(ctx context.Context, id domain.RunnerID, image, content string) (bool, error) {
	n, err := s.exec(ctx, "note host box image", "UPDATE machines SET box_image = $2, box_content = $3 WHERE id = $1 AND (box_image, box_content) <> ($2, $3)",
		string(id), image, content)
	return n == 1, err
}

// NoteLayout records the layout the machine's runner lays new tasks out in, and says whether it changed.
func (s *Store) NoteLayout(ctx context.Context, id domain.RunnerID, layout domain.MachineLayout) (bool, error) {
	n, err := s.exec(ctx, "note host layout", "UPDATE machines SET layout = $2 WHERE id = $1 AND layout <> $2", string(id), string(layout))
	return n == 1, err
}

// NoteSlots records how many slots the machine's runner has.
func (s *Store) NoteSlots(ctx context.Context, id domain.RunnerID, slots int) error {
	_, err := s.exec(ctx, "note host slots", "UPDATE machines SET slots = $2 WHERE id = $1", string(id), slots)
	return err
}

// SetMachineSlots records the number of slots a person set for the machine, or clears it for nil. A link's NoteSlots never
// touches it, so a relink keeps it.
func (s *Store) SetMachineSlots(ctx context.Context, id domain.RunnerID, slots *int) error {
	return s.action(ctx, id, "set slots of", "UPDATE machines SET slots_set = $2 WHERE id = $1", slots)
}

// NoteShort records what the machine's host is short of while it holds tasks back, the zero value for nothing.
func (s *Store) NoteShort(ctx context.Context, id domain.RunnerID, short domain.HostShort) error {
	_, err := s.exec(ctx, "note host shortage", "UPDATE machines SET short_phase = $2, short_detail = $3 WHERE id = $1", string(id), short.Phase, short.Detail)
	return err
}

// SetDefaultHost makes the joined host id the one work that names no host goes to, in place of any other, or clears it for an empty id.
func (s *Store) SetDefaultHost(ctx context.Context, id domain.RunnerID) error {
	if id == "" {
		_, err := s.exec(ctx, "clear the default host", "DELETE FROM default_host")
		return err
	}
	return s.action(ctx, id, "make default", `INSERT INTO default_host (machine_id)
SELECT id FROM machines WHERE id = $1 AND pubkey IS NOT NULL AND revoked_at IS NULL FOR SHARE
ON CONFLICT (one) DO UPDATE SET machine_id = EXCLUDED.machine_id`)
}

func (s *Store) Unlinked(ctx context.Context, id domain.RunnerID, gen int64) error {
	_, err := s.exec(ctx, "unlink host", "UPDATE machines SET holder_addr = '' WHERE id = $1 AND link_gen = $2", string(id), gen)
	return err
}

func (s *Store) DrainMachine(ctx context.Context, id domain.RunnerID, at time.Time) error {
	return s.action(ctx, id, "drain", "UPDATE machines SET draining_since = COALESCE(draining_since, $2) WHERE id = $1", at)
}

func (s *Store) ResumeMachine(ctx context.Context, id domain.RunnerID) error {
	return s.action(ctx, id, "resume", "UPDATE machines SET draining_since = NULL WHERE id = $1")
}

func (s *Store) DisconnectMachine(ctx context.Context, id domain.RunnerID) error {
	return s.action(ctx, id, "disconnect", "UPDATE machines SET link_gen = link_gen + 1, holder_addr = '' WHERE id = $1")
}

func (s *Store) RevokeMachine(ctx context.Context, id domain.RunnerID, at time.Time) error {
	return s.action(ctx, id, "revoke", `WITH d AS (DELETE FROM default_host WHERE machine_id = $1) UPDATE machines SET revoked_at = COALESCE(revoked_at, $2), link_gen = link_gen + 1,
	holder_addr = '', join_hash = NULL, join_expires_at = NULL WHERE id = $1`, at)
}

func (s *Store) RemoveMachine(ctx context.Context, id domain.RunnerID) error {
	n, err := s.exec(ctx, "remove host", "DELETE FROM machines WHERE id = $1 AND (revoked_at IS NOT NULL OR pubkey IS NULL)", string(id))
	if err != nil || n == 1 {
		return err
	}
	if _, err := s.Machine(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("remove host %s: %w", id, domain.ErrNotRevoked)
}

// action runs a row action and returns domain.ErrNotFound when no machine has the id.
func (s *Store) action(ctx context.Context, id domain.RunnerID, what, sql string, args ...any) error {
	n, err := s.exec(ctx, what+" host", sql, append([]any{string(id)}, args...)...)
	if err == nil && n == 0 {
		return fmt.Errorf("%s host %s: %w", what, id, domain.ErrNotFound)
	}
	return err
}

func (s *Store) exec(ctx context.Context, what, sql string, args ...any) (int64, error) {
	tag, err := s.db.Exec(ctx, sql, args...)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	return tag.RowsAffected(), nil
}

// waitedAt is, for each queued task that a task waiting for the tasks it started waits for, the age of the oldest
// such waiter: the tasks a waiter started, by their event's parent, and those its "started task" notes name.
const waitedAt = `WITH waiters AS (SELECT t.id, t.created_at FROM tasks t WHERE ` + waitsForStarted + `),
waited AS (
	SELECT q.id AS task, w.created_at FROM waiters w
	JOIN tasks q ON q.state = 'queued' AND q.event_source = $2 AND q.event_context->>'parent' = w.id
	UNION ALL
	SELECT substring(e.data->>'text' FROM $3), w.created_at FROM waiters w
	JOIN task_events e ON e.task_id = w.id AND e.kind = $4 AND e.data->>'text' ~ $3)
SELECT task, min(created_at) AS at FROM waited GROUP BY task`

// queuedSince is when each task joined the queue: the time of its newest state row, which for a queued task is its move to
// queued, as a reopen makes, or else when it was made.
const queuedSince = "LEFT JOIN LATERAL (SELECT e.at FROM task_events e WHERE e.task_id = t.id AND e.kind = '" + string(domain.KindState) +
	"' ORDER BY e.seq DESC LIMIT 1) m ON true "

// waitingQuery reads cols of the queued tasks in queue order, up to the limit in $1, which is none for NULL. WaitingTasks
// and WaitingQueue both read it, so they share one order.
func waitingQuery(cols string) string {
	return "WITH a AS (" + waitedAt + ") SELECT " + cols + " FROM tasks t LEFT JOIN a ON a.task = t.id " + queuedSince +
		"WHERE t.state = 'queued' ORDER BY NOT t.person_waits, LEAST(COALESCE(m.at, t.created_at), a.at), COALESCE(m.at, t.created_at), t.id LIMIT $1"
}

// WaitingQueue lists every queued task with the slots it holds, in the order of WaitingTasks.
func (s *Store) WaitingQueue(ctx context.Context) ([]domain.QueuedTask, error) {
	rows, err := s.db.Query(ctx, waitingQuery("t.id, GREATEST(t.boxes, 1)"), nil, string(domain.TaskSource), startedNote, string(domain.KindNote))
	if err != nil {
		return nil, fmt.Errorf("waiting queue: %w", err)
	}
	queue, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.QueuedTask])
	if err != nil {
		return nil, fmt.Errorf("waiting queue: %w", err)
	}
	return queue, nil
}

// WaitingTasks lists up to limit queued tasks in queue order: those a person waits on first, then the rest, each task at
// the time it joined the queue, or at the age of the oldest task that waits for it when that is older, since that
// task's report waits on it. It is one query per call.
func (s *Store) WaitingTasks(ctx context.Context, limit int) ([]domain.TaskID, error) {
	rows, err := s.db.Query(ctx, waitingQuery("t.id"), limit, string(domain.TaskSource), startedNote, string(domain.KindNote))
	if err != nil {
		return nil, fmt.Errorf("waiting tasks: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[domain.TaskID])
	if err != nil {
		return nil, fmt.Errorf("waiting tasks: %w", err)
	}
	return ids, nil
}

// DeliveringTasks lists the tasks that owe a delivery, oldest first.
func (s *Store) DeliveringTasks(ctx context.Context) ([]domain.TaskID, error) {
	rows, err := s.db.Query(ctx, "SELECT id FROM tasks WHERE state = 'delivering' ORDER BY created_at, id")
	if err != nil {
		return nil, fmt.Errorf("delivering tasks: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[domain.TaskID])
	if err != nil {
		return nil, fmt.Errorf("delivering tasks: %w", err)
	}
	return ids, nil
}

func (s *Store) QueuedPrepares(ctx context.Context, id domain.RunnerID) ([]domain.TaskID, error) {
	rows, err := s.db.Query(ctx, "SELECT id FROM tasks WHERE state = 'queued' AND prepare->>'machine' = $1 ORDER BY created_at, id", string(id))
	if err != nil {
		return nil, fmt.Errorf("queued Prepare tasks for %s: %w", id, err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[domain.TaskID])
	if err != nil {
		return nil, fmt.Errorf("queued Prepare tasks for %s: %w", id, err)
	}
	return ids, nil
}

// keptDoneTold is a done task inside its keep window with a person's held line among its newest tail rows ($3) since it
// ended: a line a replica that does not hold the task's link stored and could not type.
const keptDoneTold = `state = 'done' AND (keep_until IS NULL OR keep_until > $2) AND EXISTS (SELECT 1 FROM task_events e
	WHERE e.task_id = tasks.id AND e.seq > tasks.last_seq - $3 AND e.kind = 'message' AND e.at >= tasks.ended_at
	AND e.data->>'held' IS NOT NULL)`

// TasksToType is, in one read, the tasks on the machine and its done tasks that keep their session and were told a held
// line since they ended, as of now: those whose lines the link's sweep types. tail bounds the rows read of each done task.
func (s *Store) TasksToType(ctx context.Context, id domain.RunnerID, now time.Time, tail int) ([]domain.Task, error) {
	q := selectTask + "WHERE machine_id = $1 AND (state IN " + onMachine + " OR " + keptDoneTold + ") ORDER BY created_at, id"
	rows, err := s.db.Query(ctx, q, string(id), now, tail)
	if err != nil {
		return nil, fmt.Errorf("tasks to type on %s: %w", id, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Task, error) { return scanTask(r) })
	if err != nil {
		return nil, fmt.Errorf("tasks to type on %s: %w", id, err)
	}
	return out, nil
}

func (s *Store) TasksOn(ctx context.Context, id domain.RunnerID) ([]domain.Task, error) {
	rows, err := s.db.Query(ctx, selectTask+"WHERE machine_id = $1 AND state IN "+onMachine+" ORDER BY created_at, id", string(id))
	if err != nil {
		return nil, fmt.Errorf("tasks on %s: %w", id, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Task, error) { return scanTask(r) })
	if err != nil {
		return nil, fmt.Errorf("tasks on %s: %w", id, err)
	}
	return out, nil
}
