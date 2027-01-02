package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Watches reads every person's watched scopes; a stored level other than all watches nothing.
func (s *Store) Watches(ctx context.Context) (map[domain.Person]domain.Watches, error) {
	rows, err := s.db.Query(ctx, "SELECT person, scope FROM notify_levels WHERE level = 'all'")
	if err != nil {
		return nil, fmt.Errorf("watches: %w", err)
	}
	defer rows.Close()
	out := map[domain.Person]domain.Watches{}
	for rows.Next() {
		var p, scope string
		if err := rows.Scan(&p, &scope); err != nil {
			return nil, fmt.Errorf("watches: %w", err)
		}
		if out[domain.Person(p)] == nil {
			out[domain.Person(p)] = domain.Watches{}
		}
		out[domain.Person(p)][scope] = true
	}
	return out, rows.Err() //nolint:wrapcheck // the rows name nothing more
}

// KnownPeople lists the people the portal has seen: those who watch something, those who opened a task, and forge accounts.
func (s *Store) KnownPeople(ctx context.Context) ([]domain.Person, error) {
	rows, err := s.db.Query(ctx, `SELECT person FROM notify_levels UNION SELECT person FROM task_seen UNION SELECT forge_host || '/' || forge_user_id FROM people`)
	if err != nil {
		return nil, fmt.Errorf("known people: %w", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[domain.Person])
	return got, err //nolint:wrapcheck // the rows name nothing more
}

func (s *Store) SetWatch(ctx context.Context, p domain.Person, scope string, on bool) error {
	var err error
	if on {
		_, err = s.db.Exec(ctx, `INSERT INTO notify_levels (person, scope, level) VALUES ($1, $2, 'all')
			ON CONFLICT (person, scope) DO UPDATE SET level = 'all'`, string(p), scope)
	} else {
		_, err = s.db.Exec(ctx, "DELETE FROM notify_levels WHERE person = $1 AND scope = $2", string(p), scope)
	}
	if err != nil {
		return fmt.Errorf("set watch of %s: %w", p, err)
	}
	return nil
}

// PushPeople lists the people whose repositories, as last read, include repo with push.
func (s *Store) PushPeople(ctx context.Context, repo domain.Repo) ([]domain.Person, error) {
	rows, err := s.db.Query(ctx, `SELECT forge_host || '/' || forge_user_id FROM person_repositories
		WHERE repositories @> jsonb_build_array(jsonb_build_object('repo', $1::text, 'push', true))`, repo.String())
	if err != nil {
		return nil, fmt.Errorf("people with push on %s: %w", repo, err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make([]domain.Person, len(got))
	for i, g := range got {
		out[i] = domain.Person(g)
	}
	return out, err //nolint:wrapcheck // the rows name nothing more
}

// OpenAsks reads the asks of the tasks that are neither answered nor superseded.
func (s *Store) OpenAsks(ctx context.Context, ids []domain.TaskID) ([]domain.Ask, error) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = string(id)
	}
	return s.askRows(ctx, "WHERE task_id = ANY($1) AND answer IS NULL AND superseded_at IS NULL ORDER BY id", keys)
}

// InboxOf reads what may hold something for p, from since on: asks open or decided since, tasks that ended since which
// p or an event started, the running tasks p or an event started, and refused requests undecided or decided since, with
// their tasks or p's held Boxes they were refused in. Who each reaches is the portal's to say.
func (s *Store) InboxOf(ctx context.Context, p domain.Person, since time.Time) (domain.InboxRead, error) {
	asks, err := s.askRows(ctx, `WHERE superseded_at IS NULL AND (kind <> 'propose' OR created_at >= $1)
		AND (answer IS NULL OR COALESCE(answered_at, created_at) >= $1) ORDER BY id`, since)
	if err != nil {
		return domain.InboxRead{}, err
	}
	rows, err := s.pool.Query(ctx, selectBlocked+"WHERE decision = '' AND proxy = $2 AND entry <> '' AND last_at >= $1 ORDER BY id", since, string(domain.BoxProxy))
	if err != nil {
		return domain.InboxRead{}, fmt.Errorf("open blocked requests: %w", err)
	}
	blocked, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.BlockedRequest, error) { return scanBlocked(r) })
	if err != nil {
		return domain.InboxRead{}, fmt.Errorf("open blocked requests: %w", err)
	}
	decided, decidedTasks, err := s.decidedSince(ctx, since)
	if err != nil {
		return domain.InboxRead{}, err
	}
	var keys []string
	for _, a := range asks {
		keys = append(keys, string(a.Task))
	}
	keys, boxKeys := splitHeld(append(keys, refusedKeys(blocked)...))
	_, decidedBoxes := splitHeld(refusedKeys(decided))
	boxKeys = append(boxKeys, decidedBoxes...)
	boxes, err := s.boxRows(ctx, "WHERE owner = $1 AND state <> 'deleted' AND key = ANY($2) ORDER BY id", string(p), boxKeys)
	if err != nil {
		return domain.InboxRead{}, fmt.Errorf("inbox boxes of %s: %w", p, err)
	}
	rows, err = s.db.Query(ctx, selectTask+`WHERE id = ANY($1) OR (state IN ('done', 'failed', 'unanswered') AND ended_at >= $2
		AND (started_by = $3 OR started_by LIKE $4)) OR (state = 'running' AND (started_by = $3 OR started_by LIKE $4)) ORDER BY id`, keys, since, string(p), domain.EventStarterPrefix+"%")
	if err != nil {
		return domain.InboxRead{}, fmt.Errorf("inbox tasks of %s: %w", p, err)
	}
	tasks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Task, error) { return scanTask(r) })
	if err != nil {
		return domain.InboxRead{}, fmt.Errorf("inbox tasks of %s: %w", p, err)
	}
	return domain.InboxRead{Tasks: tasks, Asks: asks, Blocked: blocked, Decided: decided, DecidedTasks: decidedTasks, Boxes: boxes}, nil
}

func refusedKeys(list []domain.BlockedRequest) []string {
	keys := make([]string, len(list))
	for i, b := range list {
		keys[i] = string(b.Task)
	}
	return keys
}

// splitHeld parts keys into those of tasks and those of held Boxes.
func splitHeld(keys []string) (tasks, boxes []string) {
	for _, k := range keys {
		if domain.IsHeldBox(domain.TaskID(k)) {
			boxes = append(boxes, k)
		} else {
			tasks = append(tasks, k)
		}
	}
	return tasks, boxes
}

// decidedSince reads the requests decided from since on, with their tasks, for the Inbox's Done list.
func (s *Store) decidedSince(ctx context.Context, since time.Time) ([]domain.BlockedRequest, []domain.Task, error) {
	rows, err := s.pool.Query(ctx, selectBlocked+"WHERE decision <> '' AND proxy = $2 AND entry <> '' AND decided_at >= $1 ORDER BY id", since, string(domain.BoxProxy))
	if err != nil {
		return nil, nil, fmt.Errorf("decided blocked requests: %w", err)
	}
	decided, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.BlockedRequest, error) { return scanBlocked(r) })
	if err != nil {
		return nil, nil, fmt.Errorf("decided blocked requests: %w", err)
	}
	if len(decided) == 0 {
		return nil, nil, nil
	}
	rows, err = s.db.Query(ctx, selectTask+"WHERE id = ANY($1) ORDER BY id", refusedKeys(decided))
	if err != nil {
		return nil, nil, fmt.Errorf("tasks of decided blocked requests: %w", err)
	}
	tasks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Task, error) { return scanTask(r) })
	if err != nil {
		return nil, nil, fmt.Errorf("tasks of decided blocked requests: %w", err)
	}
	return decided, tasks, nil
}

// InboxStamp names the state of everything InboxOf and Seen read for p: the tasks the sight sees, every ask, every
// refused request, which held Boxes p has and p's openings. Each new ask or refused request, and each write of a column
// the Inbox shows, takes a fresh number from inbox_rev (migration 00116), an undo included, so the newest of them, read
// from the rev index, differs after any of them. Openings can be undone (RestoreSeen), so a sum of each one's hash stands for them.
func (s *Store) InboxStamp(ctx context.Context, p domain.Person, sight domain.Sight) (string, error) {
	var stamp string
	err := s.db.QueryRow(ctx, "SELECT concat_ws('.', "+taskStampOf+`,
		(SELECT COALESCE(max(rev), 0) FROM asks),
		(SELECT COALESCE(max(rev), 0) FROM blocked_requests),
		(SELECT COALESCE(sum(hashtextextended(key, 0)), 0) FROM boxes WHERE owner = $2 AND state <> 'deleted'),
		(SELECT count(*) || '.' || COALESCE(sum(hashtextextended(task_id || '|' || seen_at, 0)), 0) FROM task_seen WHERE person = $2))`,
		sightKeys(sight), string(p)).Scan(&stamp)
	if err != nil {
		return "", fmt.Errorf("inbox stamp of %s: %w", p, err)
	}
	return stamp, nil
}

// Seen reads when p last opened each of the tasks.
func (s *Store) Seen(ctx context.Context, p domain.Person, ids []domain.TaskID) (map[domain.TaskID]time.Time, error) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = string(id)
	}
	rows, err := s.db.Query(ctx, "SELECT task_id, seen_at FROM task_seen WHERE person = $1 AND task_id = ANY($2)", string(p), keys)
	if err != nil {
		return nil, fmt.Errorf("seen tasks of %s: %w", p, err)
	}
	defer rows.Close()
	out := map[domain.TaskID]time.Time{}
	for rows.Next() {
		var id string
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("seen tasks of %s: %w", p, err)
		}
		out[domain.TaskID(id)] = at
	}
	return out, rows.Err() //nolint:wrapcheck // the rows name nothing more
}

// MarkSeen records that p opened the task now.
func (s *Store) MarkSeen(ctx context.Context, p domain.Person, id domain.TaskID) error {
	_, err := s.db.Exec(ctx, `INSERT INTO task_seen (person, task_id) VALUES ($1, $2)
		ON CONFLICT (person, task_id) DO UPDATE SET seen_at = now()`, string(p), string(id))
	if err != nil {
		return fmt.Errorf("mark %s seen by %s: %w", id, p, err)
	}
	return nil
}

// MarkAllSeen records that p opened each of the tasks now, in one statement, and returns when p had opened each before,
// the zero time for a task not opened until now, so that RestoreSeen can put it back.
func (s *Store) MarkAllSeen(ctx context.Context, p domain.Person, ids []domain.TaskID) (map[domain.TaskID]time.Time, error) {
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(keys, string(id)) {
			keys = append(keys, string(id))
		}
	}
	rows, err := s.db.Query(ctx, `WITH prev AS (SELECT task_id, seen_at FROM task_seen WHERE person = $1 AND task_id = ANY($2))
		INSERT INTO task_seen (person, task_id) SELECT $1, k FROM unnest($2::text[]) AS k
		ON CONFLICT (person, task_id) DO UPDATE SET seen_at = now()
		RETURNING task_id, (SELECT seen_at FROM prev WHERE prev.task_id = task_seen.task_id)`, string(p), keys)
	if err != nil {
		return nil, fmt.Errorf("mark %d tasks seen by %s: %w", len(keys), p, err)
	}
	defer rows.Close()
	out := map[domain.TaskID]time.Time{}
	for rows.Next() {
		var id string
		var was *time.Time
		if err := rows.Scan(&id, &was); err != nil {
			return nil, fmt.Errorf("mark %d tasks seen by %s: %w", len(keys), p, err)
		}
		out[domain.TaskID(id)] = time.Time{}
		if was != nil {
			out[domain.TaskID(id)] = *was
		}
	}
	return out, rows.Err() //nolint:wrapcheck // the rows name nothing more
}

// RestoreSeen sets when p had opened each task, as MarkAllSeen returned it, and forgets p's opening of one that had none.
func (s *Store) RestoreSeen(ctx context.Context, p domain.Person, was map[domain.TaskID]time.Time) error {
	var never, ids []string
	var ats []time.Time
	for id, at := range was {
		if at.IsZero() {
			never = append(never, string(id))
		} else {
			ids, ats = append(ids, string(id)), append(ats, at)
		}
	}
	_, err := s.db.Exec(ctx, `WITH forgotten AS (DELETE FROM task_seen WHERE person = $1 AND task_id = ANY($2))
		INSERT INTO task_seen (person, task_id, seen_at) SELECT $1, k, a FROM unnest($3::text[], $4::timestamptz[]) AS u(k, a)
		ON CONFLICT (person, task_id) DO UPDATE SET seen_at = EXCLUDED.seen_at`, string(p), never, ids, ats)
	if err != nil {
		return fmt.Errorf("restore the tasks seen by %s: %w", p, err)
	}
	return nil
}

// Sealer seals a secret before the store keeps it, and opens it again.
type Sealer interface {
	Seal(plain []byte) ([]byte, string, error)
	Open(sealed []byte, keyID string) ([]byte, error)
}

// PushKey is the portal's Web Push key pair, minted once by the first caller to find none. The private half is
// kept sealed.
func (s *Store) PushKey(ctx context.Context, box Sealer, mint func() (public, private string, err error)) (public, private string, err error) {
	read := func() error {
		var sealed []byte
		var keyID string
		if err := s.db.QueryRow(ctx, "SELECT public_key, private_key, key_id FROM web_push_key").Scan(&public, &sealed, &keyID); err != nil {
			return err //nolint:wrapcheck // the caller tells no rows apart
		}
		plain, err := box.Open(sealed, keyID)
		if err != nil {
			return fmt.Errorf("open the web push key: %w", err)
		}
		private = string(plain)
		return nil
	}
	if err = read(); err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return public, private, err
	}
	if public, private, err = mint(); err != nil {
		return "", "", err
	}
	sealed, keyID, err := box.Seal([]byte(private))
	if err != nil {
		return "", "", fmt.Errorf("seal the web push key: %w", err)
	}
	if _, err = s.db.Exec(ctx, "INSERT INTO web_push_key (public_key, private_key, key_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", public, sealed, keyID); err != nil {
		return "", "", fmt.Errorf("keep the web push key: %w", err)
	}
	return public, private, read()
}

// PushSubscription is a browser's Web Push endpoint and its keys.
type PushSubscription struct {
	Endpoint, P256dh, Auth string
}

func (s *Store) SavePushSubscription(ctx context.Context, p domain.Person, sub PushSubscription) error {
	_, err := s.db.Exec(ctx, `INSERT INTO push_subscriptions (endpoint, person, p256dh, auth) VALUES ($1, $2, $3, $4)
		ON CONFLICT (endpoint) DO UPDATE SET person = EXCLUDED.person, p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth`,
		sub.Endpoint, string(p), sub.P256dh, sub.Auth)
	if err != nil {
		return fmt.Errorf("keep the push subscription of %s: %w", p, err)
	}
	return nil
}

func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM push_subscriptions WHERE endpoint = $1", endpoint); err != nil {
		return fmt.Errorf("drop a push subscription: %w", err)
	}
	return nil
}

func (s *Store) PushSubscriptions(ctx context.Context, p domain.Person) ([]PushSubscription, error) {
	rows, err := s.db.Query(ctx, "SELECT endpoint, p256dh, auth FROM push_subscriptions WHERE person = $1", string(p))
	if err != nil {
		return nil, fmt.Errorf("push subscriptions of %s: %w", p, err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PushSubscription]) //nolint:wrapcheck // the rows name nothing more
}

// ClaimNotices takes the asks and the ended tasks nobody was told about yet, so that one replica sends each once.
func (s *Store) ClaimNotices(ctx context.Context) ([]domain.Notice, error) {
	rows, err := s.db.Query(ctx, "UPDATE asks SET notified_at = now() WHERE notified_at IS NULL RETURNING "+askColumns)
	if err != nil {
		return nil, fmt.Errorf("claim asks: %w", err)
	}
	asks, err := pgx.CollectRows(rows, scanAsk)
	if err != nil {
		return nil, fmt.Errorf("claim asks: %w", err)
	}
	var out []domain.Notice
	for i := range asks {
		out = append(out, domain.Notice{Ask: &asks[i], Task: asks[i].Task})
	}
	rows, err = s.db.Query(ctx, `UPDATE tasks SET end_notified_at = now()
		WHERE end_notified_at IS NULL AND state IN ('done', 'failed', 'unanswered') RETURNING id`)
	if err != nil {
		return nil, fmt.Errorf("claim ended tasks: %w", err)
	}
	ended, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ended {
		out = append(out, domain.Notice{Task: domain.TaskID(id)})
	}
	return out, err //nolint:wrapcheck // the rows name nothing more
}
