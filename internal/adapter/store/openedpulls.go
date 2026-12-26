package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// maxOpenedPulls caps how many addresses OpenedPulls gives, which a proxy keeps in its policy.
const maxOpenedPulls = 100

// ThreadTask is the task of the thread of pull request or issue number on repo: the one a mention there started, which
// the thread's index makes one at most, else the newest task whose output row is that pull request, of those
// OpenedPulls counts. False when neither is.
func (s *Store) ThreadTask(ctx context.Context, repo domain.Repo, number int) (domain.TaskID, bool, error) {
	var id string
	err := s.db.QueryRow(ctx, `SELECT id FROM (
			SELECT t.id, 0 AS rank, t.created_at AS at FROM tasks t WHERE t.thread = $4
			UNION ALL
			SELECT t.id, 1, e.at FROM task_events e JOIN tasks t ON t.id = e.task_id
			WHERE t.repo_host = $1 AND t.repo_path = $2 AND t.draft_of = '' AND t.arm_run = ''
				AND e.kind = 'output' AND e.data->>'kind' = 'pull_request' AND lower(e.data->>'url') = $3
		) found ORDER BY rank, at DESC, id DESC LIMIT 1`,
		string(repo.Host), string(repo.Path), strings.ToLower(fmt.Sprintf("https://%s/pull/%d", repo, number)),
		string(domain.ThreadOf(repo, number))).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("the task of %s#%d: %w", repo, number, err)
	}
	return domain.TaskID(id), true, nil
}

// OpenedPulls lists the addresses of the pull requests that moor's tasks opened on repo, newest first, each once. A
// draft the person tried and a task a Try measured are left out, since a Try's pull requests live on a shadow forge,
// and so is any address that is not a pull request of repo.
func (s *Store) OpenedPulls(ctx context.Context, repo domain.Repo) ([]string, error) {
	// A pull request's address ends in its number, so what follows the prefix must be digits. starts_with takes the
	// prefix literally, which a LIKE pattern would not for an underscore in a repository name.
	prefix := strings.ToLower("https://" + repo.String() + "/pull/")
	rows, err := s.db.Query(ctx, `SELECT e.data->>'url' FROM task_events e JOIN tasks t ON t.id = e.task_id
		WHERE t.repo_host = $1 AND t.repo_path = $2
			AND t.draft_of = '' AND t.arm_run = ''
			AND e.kind = 'output' AND e.data->>'kind' = 'pull_request'
			AND starts_with(lower(e.data->>'url'), $3) AND substr(lower(e.data->>'url'), length($3) + 1) ~ '^[0-9]+$'
		GROUP BY e.data->>'url' ORDER BY max(e.at) DESC, e.data->>'url' DESC LIMIT $4`,
		string(repo.Host), string(repo.Path), prefix, maxOpenedPulls)
	if err != nil {
		return nil, fmt.Errorf("pull requests on %s: %w", repo, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, fmt.Errorf("pull requests on %s: %w", repo, err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pull requests on %s: %w", repo, err)
	}
	return out, nil
}
