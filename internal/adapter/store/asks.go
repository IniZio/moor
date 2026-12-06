package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const askColumns = `id, task_id, call_key, kind, text, options, created_at, answer, answered_by, superseded_at IS NOT NULL, branch, change, repo_spec_base, repo_spec_text, expires_at, delivery, undelivered, answered_at, task_spec_file, task_spec_base, task_spec_text, decision`

const selectAsks = `SELECT ` + askColumns + ` FROM asks `

func scanAsk(row pgx.CollectableRow) (domain.Ask, error) {
	var a domain.Ask
	var answer, specText, taskFile, taskText *string
	var specBase, taskBase *int
	var expires, answeredAt *time.Time
	if err := row.Scan(&a.ID, &a.Task, &a.Key, &a.Kind, &a.Text, &a.Options, &a.Created, &answer, &a.By, &a.Superseded, &a.Branch, &a.Change,
		&specBase, &specText, &expires, &a.Delivery, &a.Undelivered, &answeredAt, &taskFile, &taskBase, &taskText, &a.Decision); err != nil {
		return domain.Ask{}, fmt.Errorf("scan ask: %w", err)
	}
	a.Created = a.Created.UTC()
	if answer != nil {
		a.Answered, a.Answer = true, *answer
	}
	if answeredAt != nil {
		a.AnsweredAt = answeredAt.UTC()
	}
	if specBase != nil && specText != nil {
		a.Spec = &domain.SpecChange{Base: *specBase, Text: *specText}
	}
	if taskFile != nil && taskBase != nil && taskText != nil {
		a.Spec = &domain.SpecChange{File: *taskFile, Base: *taskBase, Text: *taskText}
	}
	if expires != nil {
		a.Expires = expires.UTC()
	}
	return a, nil
}

func (s *Store) askRows(ctx context.Context, where string, args ...any) ([]domain.Ask, error) {
	rows, err := s.db.Query(ctx, selectAsks+where, args...)
	if err != nil {
		return nil, fmt.Errorf("asks: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanAsk)
	if err != nil {
		return nil, fmt.Errorf("asks: %w", err)
	}
	return out, nil
}

// AddAsk stores a.Task's ask under a.Key once and returns the stored one, answered or not.
func (s *Store) AddAsk(ctx context.Context, a domain.Ask) (domain.Ask, error) {
	if a.Options == nil {
		a.Options = []string{}
	}
	// A task spec change has columns of its own, which a build from before them never reads as the repository spec's.
	var specBase, taskBase *int
	var specText, taskFile, taskText *string
	switch {
	case a.Spec != nil && a.Spec.File != "":
		taskFile, taskBase, taskText = &a.Spec.File, &a.Spec.Base, &a.Spec.Text
	case a.Spec != nil:
		specBase, specText = &a.Spec.Base, &a.Spec.Text
	}
	var expires *time.Time
	if !a.Expires.IsZero() {
		expires = &a.Expires
	}
	_, err := s.db.Exec(ctx, `INSERT INTO asks (task_id, call_key, kind, text, options, branch, change, repo_spec_base, repo_spec_text, expires_at, delivery,
		task_spec_file, task_spec_base, task_spec_text)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) ON CONFLICT (task_id, call_key) DO NOTHING`,
		string(a.Task), a.Key, string(a.Kind), a.Text, a.Options, a.Branch, a.Change, specBase, specText, expires, string(a.Delivery), taskFile, taskBase, taskText)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("add ask of %s: %w", a.Task, err)
	}
	got, err := s.askRows(ctx, "WHERE task_id = $1 AND call_key = $2", string(a.Task), a.Key)
	if err != nil || len(got) == 0 {
		return domain.Ask{}, errors.Join(err, domain.ErrNotFound)
	}
	return got[0], nil
}

// Asks lists a task's asks, oldest first.
func (s *Store) Asks(ctx context.Context, task domain.TaskID) ([]domain.Ask, error) {
	return s.askRows(ctx, "WHERE task_id = $1 ORDER BY id", string(task))
}

// SupersedeAsks closes every open ask of the task, whose agent's session died, and counts them. A proposal stays.
func (s *Store) SupersedeAsks(ctx context.Context, task domain.TaskID) (int64, error) {
	tag, err := s.db.Exec(ctx, `UPDATE asks SET superseded_at = now() WHERE task_id = $1 AND answer IS NULL AND superseded_at IS NULL AND kind <> 'propose'`, string(task))
	if err != nil {
		return 0, fmt.Errorf("supersede the asks of %s: %w", task, err)
	}
	return tag.RowsAffected(), nil
}

// AnswerAsk records the first answer to an open ask; an answer to one answered or superseded is refused. A decision,
// the sentence that tells the agent how a person decided its proposal, makes the answer due to be typed.
func (s *Store) AnswerAsk(ctx context.Context, task domain.TaskID, id int64, answer, decision string, by domain.Person) (domain.Ask, error) {
	tag, err := s.db.Exec(ctx, `UPDATE asks SET answer = $3, answered_by = $4, answered_at = now(), decision = $5,
		delivery = CASE WHEN $5 = '' THEN delivery ELSE $6 END
		WHERE task_id = $1 AND id = $2 AND answer IS NULL AND superseded_at IS NULL`, string(task), id, answer, string(by), decision, string(domain.AnswerDue))
	if err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", id, task, err)
	}
	got, err := s.askRows(ctx, "WHERE task_id = $1 AND id = $2", string(task), id)
	switch {
	case err != nil:
		return domain.Ask{}, err
	case len(got) == 0:
		return domain.Ask{}, domain.ErrNotFound
	case tag.RowsAffected() == 0 && got[0].Superseded:
		return got[0], fmt.Errorf("ask %d of %s: %w: superseded, its agent was relaunched", id, task, domain.ErrRefused)
	case tag.RowsAffected() == 0:
		return got[0], fmt.Errorf("ask %d of %s: %w: answered already", id, task, domain.ErrRefused)
	}
	return got[0], nil
}

// DeliverAsk keeps how typing an answered ask's answer into its agent's terminal went. An ask whose answer is the
// result of its call, that no agent takes, or that has no answer yet, is refused.
func (s *Store) DeliverAsk(ctx context.Context, task domain.TaskID, id int64, d domain.AnswerDelivery, why string) (domain.Ask, error) {
	tag, err := s.db.Exec(ctx, `UPDATE asks SET delivery = $3, undelivered = $4 WHERE task_id = $1 AND id = $2 AND answer IS NOT NULL AND delivery NOT IN ('', $5)`,
		string(task), id, string(d), why, string(domain.AnswerNotNeeded))
	if err != nil {
		return domain.Ask{}, fmt.Errorf("deliver ask %d of %s: %w", id, task, err)
	}
	got, err := s.askRows(ctx, "WHERE task_id = $1 AND id = $2", string(task), id)
	switch {
	case err != nil:
		return domain.Ask{}, err
	case len(got) == 0:
		return domain.Ask{}, domain.ErrNotFound
	case tag.RowsAffected() == 0:
		return got[0], fmt.Errorf("ask %d of %s: %w: its answer is not typed to the agent", id, task, domain.ErrRefused)
	}
	return got[0], nil
}

// ClaimAsk marks an answer due or failed as delivered before it is typed, so only one caller types it. An ask
// claimed already, or with no answer to type, is refused.
func (s *Store) ClaimAsk(ctx context.Context, task domain.TaskID, id int64) (domain.Ask, error) {
	tag, err := s.db.Exec(ctx, `UPDATE asks SET delivery = $3, undelivered = '' WHERE task_id = $1 AND id = $2 AND answer IS NOT NULL AND delivery IN ($4, $5)`,
		string(task), id, string(domain.AnswerDelivered), string(domain.AnswerDue), string(domain.AnswerUndelivered))
	if err != nil {
		return domain.Ask{}, fmt.Errorf("claim ask %d of %s: %w", id, task, err)
	}
	got, err := s.askRows(ctx, "WHERE task_id = $1 AND id = $2", string(task), id)
	switch {
	case err != nil:
		return domain.Ask{}, err
	case len(got) == 0:
		return domain.Ask{}, domain.ErrNotFound
	case tag.RowsAffected() == 0:
		return got[0], fmt.Errorf("ask %d of %s: %w: its answer is typed already or has none to type", id, task, domain.ErrRefused)
	}
	return got[0], nil
}
