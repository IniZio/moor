package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// repoSpecDoc is the doc of a proposal of the task's repository spec; a task spec's, a saved task's and the organisation
// settings' is the file.
const repoSpecDoc = "repo_spec"

// askColumns read a proposal's document from doc, or from the columns a build from before doc wrote.
const askColumns = `id, COALESCE(task_id, ''), proposed_by, call_key, kind, text, options, created_at, answer, answered_by, superseded_at IS NOT NULL, branch, change, ` +
	`COALESCE(doc, task_spec_file, CASE WHEN repo_spec_base IS NOT NULL THEN '` + repoSpecDoc + `' END), COALESCE(doc_base, task_spec_base, repo_spec_base), ` +
	`COALESCE(doc_text, task_spec_text, repo_spec_text), expires_at, delivery, undelivered, answered_at, decision, COALESCE(answer_line, ''), COALESCE(doc_repo, ''), COALESCE(doc_held_repo, '')`

const selectAsks = `SELECT ` + askColumns + ` FROM asks `

func scanAsk(row pgx.CollectableRow) (domain.Ask, error) {
	var a domain.Ask
	var answer, doc, docText *string
	var docBase *int
	var docRepo, docHeld string
	var expires, answeredAt *time.Time
	if err := row.Scan(&a.ID, &a.Task, &a.From, &a.Key, &a.Kind, &a.Text, &a.Options, &a.Created, &answer, &a.By, &a.Superseded, &a.Branch, &a.Change,
		&doc, &docBase, &docText, &expires, &a.Delivery, &a.Undelivered, &answeredAt, &a.Decision, &a.Line, &docRepo, &docHeld); err != nil {
		return domain.Ask{}, fmt.Errorf("scan ask: %w", err)
	}
	a.Created = a.Created.UTC()
	if answer != nil {
		a.Answered, a.Answer = true, *answer
	}
	if answeredAt != nil {
		a.AnsweredAt = answeredAt.UTC()
	}
	if doc != nil && docBase != nil && docText != nil {
		a.Spec = specOf(*doc, *docBase, *docText, docRepo, docHeld)
	}
	if expires != nil {
		a.Expires = expires.UTC()
	}
	return a, nil
}

// specOf is the change a proposal's doc columns hold. A repository spec's names the repository it changes when that is
// not its task's own, by doc_repo for a link and by doc_held_repo for edits of a repository the thread holds.
func specOf(doc string, base int, text, docRepo, docHeld string) *domain.SpecChange {
	c := &domain.SpecChange{File: doc, Base: base, Text: text}
	if doc != repoSpecDoc {
		return c
	}
	c.File, c.Repo = "", repoOfKey(docRepo)
	if docHeld != "" {
		c.Repo, c.Reach = repoOfKey(docHeld), domain.ReachHeld
	}
	return c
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

// AddAsk stores a.Task's ask under a.Key once and returns the stored one, answered or not. One added answered is stored
// with its answer, its By and its Decision in the same write, so no reader ever finds it open.
func (s *Store) AddAsk(ctx context.Context, a domain.Ask) (domain.Ask, error) {
	if a.Options == nil {
		a.Options = []string{}
	}
	// The columns a build from before doc reads are written too: repo_spec_* for the repository spec, task_spec_* for a
	// task spec. The organisation settings have none, so such a build never applies them to either.
	var doc, specText, taskFile, taskText, docText *string
	var specBase, taskBase, docBase *int
	if a.Spec != nil {
		docBase, docText = &a.Spec.Base, &a.Spec.Text
		switch a.Spec.Kind() {
		case domain.SavedTaskKind, domain.TaskSpecKind:
			doc, taskFile, taskBase, taskText = &a.Spec.File, &a.Spec.File, &a.Spec.Base, &a.Spec.Text
		case domain.RepoSpecKind:
			name := repoSpecDoc
			doc, specBase, specText = &name, &a.Spec.Base, &a.Spec.Text
		case domain.SettingsKind, domain.BoxKind:
			doc = &a.Spec.File
		}
	}
	var expires *time.Time
	if !a.Expires.IsZero() {
		expires = &a.Expires
	}
	docRepo, docHeld := docRepoKeys(a.Spec)
	var answer *string
	if a.Answered {
		answer = &a.Answer
	}
	_, err := s.db.Exec(ctx, `INSERT INTO asks (task_id, call_key, kind, text, options, branch, change, doc, doc_base, doc_text, expires_at, delivery,
		repo_spec_base, repo_spec_text, task_spec_file, task_spec_base, task_spec_text, proposed_by, doc_repo, doc_held_repo,
		answer, answered_by, answered_at, decision)
		VALUES (NULLIF($1, ''), $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
		$21, $22, CASE WHEN $21::text IS NULL THEN NULL ELSE now() END, $23) ON CONFLICT DO NOTHING`,
		string(a.Task), a.Key, string(a.Kind), a.Text, a.Options, a.Branch, a.Change, doc, docBase, docText, expires, string(a.Delivery),
		specBase, specText, taskFile, taskBase, taskText, string(a.From), docRepo, docHeld, answer, string(a.By), a.Decision)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("add ask of %s: %w", a.Task, err)
	}
	got, err := s.askRows(ctx, "WHERE "+ofTask+" AND call_key = $2", string(a.Task), a.Key)
	if err != nil || len(got) == 0 {
		return domain.Ask{}, errors.Join(err, domain.ErrNotFound)
	}
	return got[0], nil
}

// docRepoKeys are the doc_repo and the doc_held_repo of a proposal's change: the repository it changes when that is not its
// task's own, in the column of how it changes it, nil for the other.
func docRepoKeys(c *domain.SpecChange) (repo, held *string) {
	if c == nil {
		return nil, nil
	}
	key := c.Repo.String()
	switch {
	case c.Links():
		return &key, nil
	case c.SetsUp():
		return nil, &key
	}
	return nil, nil
}

// repoOfKey is the repository a doc_repo of host/path names, zero for none.
func repoOfKey(key string) domain.Repo {
	host, path, ok := strings.Cut(key, "/")
	if !ok {
		return domain.Repo{}
	}
	return domain.Repo{Host: domain.RepoHost(host), Path: domain.RepoPath(path)}
}

// ofTask matches the asks of task $1, those of no task for an empty one.
const ofTask = `task_id IS NOT DISTINCT FROM NULLIF($1, '')`

// Asks lists a task's asks, oldest first.
func (s *Store) Asks(ctx context.Context, task domain.TaskID) ([]domain.Ask, error) {
	return s.askRows(ctx, "WHERE "+ofTask+" ORDER BY id", string(task))
}

// SupersedeAsks closes every open ask of the task, as a relaunch of an older desk did, and counts them. A proposal
// stays. No route calls it now: the dev seed and the tests use it to make asks of that kind, which stay stored.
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
	return s.answerAsk(ctx, DecisionClaim{Task: task, Ask: id}, answer, decision, by)
}

// AnswerHeld is AnswerAsk for the decider that holds claim c: it writes only while c is the ask's claim and has not run
// out on the database's clock, so a decider whose claim ran out records nothing over, or beside, a later decider's.
func (s *Store) AnswerHeld(ctx context.Context, c DecisionClaim, answer, decision string, by domain.Person) (domain.Ask, error) {
	return s.answerAsk(ctx, c, answer, decision, by)
}

// answerLine is the context key of the said line an answer comes from.
type answerLine struct{}

// AnswerFromLine is ctx for the answer a line said on a chat surface gives: the ask's answer keeps line, written in the
// statement that records the answer, so a second pass of the line finds the ask answered by it.
func AnswerFromLine(ctx context.Context, line string) context.Context {
	return context.WithValue(ctx, answerLine{}, line)
}

func answerLineOf(ctx context.Context) string {
	line, _ := ctx.Value(answerLine{}).(string)
	return line
}

// ErrClaimLost refuses the answer of a decider whose claim on the ask ran out or was taken by another before it wrote.
var ErrClaimLost = fmt.Errorf("%w: the claim on deciding it ran out first, so nothing was recorded", domain.ErrRefused)

func (s *Store) answerAsk(ctx context.Context, c DecisionClaim, answer, decision string, by domain.Person) (domain.Ask, error) {
	task, id := c.Task, c.Ask
	query := `UPDATE asks SET answer = $3, answered_by = $4, answered_at = now(), decision = $5, deciding_until = NULL,
		delivery = CASE WHEN $5 = '' THEN delivery ELSE $6 END, answer_line = NULLIF($7, '')
		WHERE ` + ofTask + ` AND id = $2 AND answer IS NULL AND superseded_at IS NULL`
	args := []any{string(task), id, answer, string(by), decision, string(domain.AnswerDue), answerLineOf(ctx)}
	if !c.Until.IsZero() {
		query += ` AND deciding_until = $8 AND deciding_until > now()`
		args = append(args, c.Until)
	}
	tag, err := s.db.Exec(ctx, query, args...)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", id, task, err)
	}
	got, err := s.askRows(ctx, "WHERE "+ofTask+" AND id = $2", string(task), id)
	switch {
	case err != nil:
		return domain.Ask{}, err
	case len(got) == 0:
		return domain.Ask{}, domain.ErrNotFound
	case tag.RowsAffected() == 0 && got[0].Superseded:
		return got[0], fmt.Errorf("ask %d of %s: %w: superseded, its agent was relaunched", id, task, domain.ErrRefused)
	case tag.RowsAffected() == 0 && got[0].Answered:
		return got[0], fmt.Errorf("ask %d of %s: %w: answered already", id, task, domain.ErrRefused)
	case tag.RowsAffected() == 0:
		return got[0], fmt.Errorf("ask %d of %s: %w", id, task, ErrClaimLost)
	}
	return got[0], nil
}

// DecisionClaim is one decider's claim on an open ask, which ends at Until on the database's clock. Ends is the
// earliest the claim can end on this replica's clock: its lease from just before the claim's statement was sent.
type DecisionClaim struct {
	Task  domain.TaskID
	Ask   int64
	Until time.Time
	Ends  time.Time
}

// ClaimDecision claims ask id of task for one decider for lease, in one statement on the ask's own row and on the
// database's clock, so replicas whose clocks are apart never hold it at once. It wins when the ask is open and no claim
// on it runs past now, and gives the claim, which ReleaseDecision takes back. AnswerAsk ends the claim with the answer.
// held is true when the ask is open and another claim still runs. A zero claim and held false is an ask that is not
// open, or none.
func (s *Store) ClaimDecision(ctx context.Context, task domain.TaskID, id int64, lease time.Duration) (DecisionClaim, bool, error) {
	var until time.Time
	sent := time.Now()
	err := s.db.QueryRow(ctx, `UPDATE asks SET deciding_until = now() + make_interval(secs => $3) WHERE `+ofTask+` AND id = $2
		AND answer IS NULL AND superseded_at IS NULL AND (deciding_until IS NULL OR deciding_until <= now()) RETURNING deciding_until`,
		string(task), id, lease.Seconds()).Scan(&until)
	switch {
	case err == nil:
		return DecisionClaim{Task: task, Ask: id, Until: until, Ends: sent.Add(lease)}, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return DecisionClaim{}, false, fmt.Errorf("claim the decision on ask %d of %s: %w", id, task, err)
	}
	var held bool
	err = s.db.QueryRow(ctx, `SELECT answer IS NULL AND superseded_at IS NULL FROM asks WHERE `+ofTask+` AND id = $2`, string(task), id).Scan(&held)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return DecisionClaim{}, false, fmt.Errorf("read the claim on ask %d of %s: %w", id, task, err)
	}
	return DecisionClaim{}, held, nil
}

// HoldsDecision tells whether claim c is still the ask's and has at least need left on the database's clock.
func (s *Store) HoldsDecision(ctx context.Context, c DecisionClaim, need time.Duration) (bool, error) {
	var holds bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM asks WHERE `+ofTask+` AND id = $2 AND deciding_until = $3
		AND deciding_until > now() + make_interval(secs => $4))`, string(c.Task), c.Ask, c.Until, need.Seconds()).Scan(&holds)
	if err != nil {
		return false, fmt.Errorf("read the claim on ask %d of %s: %w", c.Ask, c.Task, err)
	}
	return holds, nil
}

// ReleaseDecision ends claim c, so the next decider claims the ask at once. A claim that ended already, or another
// decider's, is left as it is.
func (s *Store) ReleaseDecision(ctx context.Context, c DecisionClaim) error {
	if _, err := s.db.Exec(ctx, `UPDATE asks SET deciding_until = NULL WHERE `+ofTask+` AND id = $2 AND deciding_until = $3`, string(c.Task), c.Ask, c.Until); err != nil {
		return fmt.Errorf("release the decision on ask %d of %s: %w", c.Ask, c.Task, err)
	}
	return nil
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
