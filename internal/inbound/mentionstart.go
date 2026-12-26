package inbound

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// startsWhenConnected is the owner's answer to whether a mention that waited for its writer to connect their account,
// or set their key, starts once they have, with no second ask: yes. Return false and Resume starts nothing.
func startsWhenConnected() bool { return true }

// startThread starts the task of a thread no task holds, for the person the comment's author is linked to, on their own
// key, in the transaction that stored the delivery: a redelivery, or the same delivery on another replica, finds the
// delivery stored and starts nothing. Two mentions on one new thread at once each try, and the thread's one-task index
// refuses the second, whose line then goes to the first's task.
func (s *Service) startThread(ctx context.Context, tx Tx, in domain.Inbound) (domain.InboundResult, []task.Effect, *heardLine, error) {
	c := in.Comment
	by, linked, err := tx.PersonOf(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: strconv.FormatInt(c.AuthorID, 10)})
	if err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("read who wrote the comment: %w", err)
	}
	if !linked {
		why := "waiting: " + c.Author + "'s " + c.Surface + " account is not connected to moor " + waitMark(*c)
		return domain.InboundResult{Outcome: why, Card: domain.CardConnect}, nil, nil, nil
	}
	out, err := s.mentionStart(ctx, tx, in, by)
	if errors.Is(err, domain.ErrThreadTaken) {
		return s.hearOnThread(ctx, tx, in)
	}
	if why := startRefusal(err); why != "" {
		return domain.InboundResult{Outcome: "not started: " + why + " " + waitMark(*c), Card: domain.CardNotStarted}, nil, nil, nil
	}
	if err != nil {
		return domain.InboundResult{}, nil, nil, err
	}
	id := out.Task.ID
	if err := tx.LinkInbound(ctx, in.Source, in.DeliveryID, id); err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("link the delivery to task %s: %w", id, err)
	}
	return domain.InboundResult{Tasks: []domain.TaskID{id}, Outcome: "started task " + string(id), Card: domain.CardStarted}, out.Effects, nil, nil
}

// hearOnThread passes the mention to the task another mention started on its thread a moment before.
func (s *Service) hearOnThread(ctx context.Context, tx Tx, in domain.Inbound) (domain.InboundResult, []task.Effect, *heardLine, error) {
	id, found, err := tx.ThreadTask(ctx, in.Comment.Repo, in.Comment.Number)
	if err != nil || !found {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("find the task that holds %s (found %v): %w", in.Comment.Thread(), found, err)
	}
	return s.hearOn(ctx, tx, in, id)
}

// waitMark names the comment a mention that did not start waits on, which ends its stored outcome: Resume finds the
// delivery by it, and the comment's text is read again from its source, never stored.
func waitMark(c domain.Comment) string {
	return fmt.Sprintf("(comment %d by %s user %d)", c.ID, c.Surface, c.AuthorID)
}

// startRefusal is the sentence that says why a start was refused as it was made, empty for any other err.
func startRefusal(err error) string {
	var (
		missing    *domain.MissingKeyError
		refused    *domain.StartRefusedError
		settings   *task.RepoSettingsError
		cannot     *domain.CannotActError
		notAllowed *domain.NotAllowedError
	)
	switch {
	case errors.As(err, &missing):
		return missing.Need()
	case errors.As(err, &refused), errors.As(err, &settings), errors.As(err, &cannot), errors.As(err, &notAllowed),
		errors.Is(err, domain.ErrBadLink), errors.Is(err, domain.ErrBadRunInput):
		return err.Error()
	}
	return ""
}

// mentionStart starts the thread's task for by: the saved task the comment begins with the name of, with the rest as its
// first message, else a prompt task whose prompt is the comment.
func (s *Service) mentionStart(ctx context.Context, tx Tx, in domain.Inbound, by domain.Person) (task.Outcome, error) {
	c := in.Comment
	saved, err := s.savedOn(ctx, c.Repo)
	if err != nil {
		return task.Outcome{}, err
	}
	names := make([]domain.SpecName, len(saved))
	for i, f := range saved {
		names[i] = f.Spec.Name
	}
	name, rest, ok := domain.PickSaved(c.Ask, names)
	if ok {
		return s.mentionSaved(ctx, tx, in, by, saved[slices.Index(names, name)], rest)
	}
	ref, _, err := s.checkout(ctx, *c)
	if err != nil {
		return task.Outcome{}, err
	}
	id, err := tx.NextTaskID(ctx)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("task number: %w", err)
	}
	said := c.Heard(in.Source)
	said.Text = c.Ask
	return task.New(tx, s.d.Clock, s.d.Config).StartByPerson(ctx, task.StartInput{ //nolint:wrapcheck // the task service's own words
		ID: id, Repo: c.Repo, By: by, RepoDefault: true, Ref: ref, Said: &said, Thread: c.Thread(),
	})
}

// savedOn lists the saved tasks that may run on repo.
func (s *Service) savedOn(ctx context.Context, repo domain.Repo) ([]domain.SpecFile, error) {
	files, err := s.d.Specs.TaskSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("task specs: %w", err)
	}
	return slices.DeleteFunc(files, func(f domain.SpecFile) bool {
		return !f.Valid() || (len(f.Spec.Repositories) > 0 && !slices.Contains(f.Spec.Repositories, repo))
	}), nil
}

// checkout is what a task started on the comment's thread checks out: an issue's default branch, or a pull request's
// head as domain.PullHead.Checkout says.
func (s *Service) checkout(ctx context.Context, c domain.Comment) (string, domain.Commit, error) {
	if c.OnIssue {
		return "", "", nil
	}
	head, err := s.d.Threads.PullHead(ctx, c.Repo, c.Number)
	if err != nil {
		return "", "", fmt.Errorf("read pull request %s: %w", c.Thread(), err)
	}
	ref, commit := head.Checkout()
	return ref, commit, nil
}

// mentionSaved starts the saved task file on the comment's thread, as a Run by by on the pull request or the repository,
// with rest as its first message. With no rest the comment is still its first row, for the reply, held for nothing.
func (s *Service) mentionSaved(ctx context.Context, tx Tx, in domain.Inbound, by domain.Person, file domain.SpecFile, rest string) (task.Outcome, error) {
	c := in.Comment
	occ, err := s.threadEvent(ctx, file, *c)
	if err != nil {
		return task.Outcome{}, err
	}
	ev, err := s.eventStart(ctx, file, runKind{}, occ, by, domain.Sight{})
	if err != nil {
		return task.Outcome{}, err
	}
	id, err := tx.NextTaskID(ctx)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("task number: %w", err)
	}
	s.number(&ev, id, runKind{})
	ev.Thread = c.Thread()
	svc := task.New(tx, s.d.Clock, s.d.Config)
	out, err := svc.StartByEvent(ctx, ev)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("start %s: %w", file.Spec.Name, err)
	}
	said := c.Heard(in.Source)
	said.Text = rest
	if rest == "" {
		said.Text = c.Ask
	} else {
		said.Held = domain.HeldStart
	}
	first, err := svc.RecordMessage(ctx, id, said)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("record the first message of task %s: %w", id, err)
	}
	out.Effects = append(append(out.Effects, first.Effects...), task.Effect{Kind: task.Started, Task: id})
	return out, nil
}

// threadEvent is the event of a Run of file on the comment's thread: the pull request, checked out as checkout says,
// or the repository for an issue.
func (s *Service) threadEvent(ctx context.Context, file domain.SpecFile, c domain.Comment) (domain.Occurrence, error) {
	if c.OnIssue || file.Spec.On.PullRequest == nil {
		return s.runEvent(ctx, file, c.Repo.String(), nil)
	}
	occ, err := s.runEvent(ctx, file, fmt.Sprintf("https://%s/pull/%d", c.Repo, c.Number), nil)
	if err != nil {
		return occ, err
	}
	occ.Ref, occ.Commit, err = s.checkout(ctx, c)
	return occ, err
}

// Resume starts the task a mention waited to start, once its writer connected their account or set their key: the
// stored delivery is taken back from its waiting outcome, so of two resumes, or a resume and a redelivery, one starts
// it. c is the comment as its source gives it now.
func (s *Service) Resume(ctx context.Context, source domain.EventSource, c domain.Comment) (domain.InboundResult, error) {
	if !startsWhenConnected() {
		return domain.InboundResult{Outcome: "a waiting mention starts only when it is written again"}, nil
	}
	var res domain.InboundResult
	var effects []task.Effect
	var heard *heardLine
	err := s.d.Store.InTx(ctx, func(tx Tx) error {
		var err error
		res, effects, heard, err = s.resume(ctx, tx, source, c)
		return err
	})
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("resume comment %d: %w", c.ID, err)
	}
	s.afterMention(ctx, effects, heard)
	return res, nil
}

func (s *Service) resume(ctx context.Context, tx Tx, source domain.EventSource, c domain.Comment) (domain.InboundResult, []task.Effect, *heardLine, error) {
	delivery, outcome, found, err := tx.WaitingDelivery(ctx, source, waitMark(c))
	if err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("find the delivery waiting on comment %d: %w", c.ID, err)
	}
	if !found {
		return domain.InboundResult{Outcome: "no mention waits on comment " + strconv.FormatInt(c.ID, 10)}, nil, nil, nil
	}
	in := domain.Inbound{Source: source, DeliveryID: delivery, Comment: &c}
	again, err := tx.ReclaimInbound(ctx, source, delivery, outcome)
	if err != nil {
		return domain.InboundResult{}, nil, nil, fmt.Errorf("reclaim the delivery: %w", err)
	}
	if !again {
		res, err := s.seen(ctx, tx, in)
		return res, nil, nil, err
	}
	return s.routeAndFinish(ctx, tx, in)
}
