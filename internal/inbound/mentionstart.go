package inbound

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// startsWhenConnected is the owner's answer to whether a mention that waited for its writer to connect their account,
// or set their key, starts once they have, with no second ask: yes. Return false and Resume starts nothing.
func startsWhenConnected() bool { return true }

// The beginnings of the outcomes of a mention on a thread no task held, which the card it asks for is read from.
const (
	outcomeStarted    = "started task "
	outcomeWaiting    = "waiting: "
	outcomeNotStarted = "not started: "
)

// cardOf is the card a mention's stored outcome asked for, CardNone for a mention that reached a task or was ignored.
func cardOf(outcome string) domain.StartCard {
	switch {
	case strings.HasPrefix(outcome, outcomeStarted):
		return domain.CardStarted
	case strings.HasPrefix(outcome, outcomeWaiting):
		return domain.CardConnect
	case strings.HasPrefix(outcome, outcomeNotStarted):
		return domain.CardNotStarted
	}
	return domain.CardNone
}

// startMention starts the task of thread k, which no task holds, for the person the comment's author is linked to, on
// their own key, in the transaction that stored the delivery: a redelivery, or the same delivery on another replica,
// finds the delivery stored and starts nothing. The first mention of a thread opens its row before it starts, as a said
// line does, so a second mention at the same instant waits for that row and reaches its task. An author not linked yet
// opens no row: the thread stays free for the next writer, and the mention waits on its comment for Connect. A start
// moor refuses leaves the row with no task, and the next linked writer's mention starts it on their own key.
func (s *Service) startMention(ctx context.Context, tx Tx, in domain.Inbound, k domain.ThreadKey, found bool) (mentioned, error) {
	c := in.Comment
	by, linked, err := tx.PersonOf(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: strconv.FormatInt(c.AuthorID, 10)})
	if err != nil {
		return mentioned{}, fmt.Errorf("read who wrote the comment: %w", err)
	}
	if !linked {
		why := outcomeWaiting + c.Author + "'s " + c.Surface + " account is not connected to moor " + c.WaitMark()
		return mentioned{res: domain.InboundResult{Outcome: why, Card: domain.CardConnect}}, nil
	}
	if !found {
		line := c.Heard(in.Source)
		opened, err := tx.OpenThread(ctx, k, domain.Thread{StartedBy: by, Line: &line}, s.d.Clock.Now())
		if err != nil {
			return mentioned{}, fmt.Errorf("open the thread: %w", err)
		}
		if !opened {
			return s.route(ctx, tx, in)
		}
	}
	return s.startOnThread(ctx, tx, in, k, by)
}

// startOnThread starts the task of thread k for by and gives the thread that task. Of two starts at once on a thread
// whose start was refused before, the second finds the thread taken and its transaction routes again.
func (s *Service) startOnThread(ctx context.Context, tx Tx, in domain.Inbound, k domain.ThreadKey, by domain.Person) (mentioned, error) {
	out, err := s.mentionStart(ctx, tx, in, by)
	if why := startRefusal(err); why != "" {
		if err := tx.ClearThreadText(ctx, k); err != nil {
			return mentioned{}, fmt.Errorf("clear the thread's text: %w", err)
		}
		why = outcomeNotStarted + why + " " + in.Comment.WaitMark()
		return mentioned{res: domain.InboundResult{Outcome: why, Card: domain.CardNotStarted}}, nil
	}
	if err != nil {
		return mentioned{}, err
	}
	id := out.Task.ID
	took, err := tx.StartThread(ctx, k, id)
	if err != nil {
		return mentioned{}, fmt.Errorf("start the thread: %w", err)
	}
	if !took {
		return mentioned{}, errRaced
	}
	if err := tx.LinkInbound(ctx, in.Source, in.DeliveryID, id); err != nil {
		return mentioned{}, fmt.Errorf("link the delivery to task %s: %w", id, err)
	}
	res := domain.InboundResult{Tasks: []domain.TaskID{id}, Outcome: outcomeStarted + string(id), Card: domain.CardStarted}
	return mentioned{res: res, effects: out.Effects}, nil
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
		ID: id, Repo: c.Repo, By: by, RepoDefault: true, Ref: ref, Prompt: said.Line(), Said: &said,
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
	head, err := s.d.Pulls.PullHead(ctx, c.Repo, c.Number)
	if err != nil {
		return "", "", fmt.Errorf("read pull request %s#%d: %w", c.Repo, c.Number, err)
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
// it. c is the comment as its source gives it now. The result names the delivery it took back.
func (s *Service) Resume(ctx context.Context, source domain.EventSource, c domain.Comment) (domain.InboundResult, error) {
	if !startsWhenConnected() {
		return domain.InboundResult{Outcome: "a waiting mention starts only when it is written again"}, nil
	}
	res, err := s.racedTx(ctx, func(tx Tx) (mentioned, error) { return s.resume(ctx, tx, source, c) })
	if err != nil {
		return domain.InboundResult{}, fmt.Errorf("resume comment %d: %w", c.ID, err)
	}
	return res, nil
}

func (s *Service) resume(ctx context.Context, tx Tx, source domain.EventSource, c domain.Comment) (mentioned, error) {
	delivery, outcome, found, err := tx.WaitingDelivery(ctx, source, c.WaitMark())
	if err != nil {
		return mentioned{}, fmt.Errorf("find the delivery waiting on comment %d: %w", c.ID, err)
	}
	if !found {
		return mentioned{res: domain.InboundResult{Outcome: "no mention waits on comment " + strconv.FormatInt(c.ID, 10)}}, nil
	}
	in := domain.Inbound{Source: source, DeliveryID: delivery, Comment: &c}
	again, err := tx.ReclaimInbound(ctx, source, delivery, outcome)
	if err != nil {
		return mentioned{}, fmt.Errorf("reclaim the delivery: %w", err)
	}
	out, err := s.seenMention(ctx, tx, in)
	if again {
		out, err = s.routeAndFinish(ctx, tx, in)
	}
	out.res.Delivery = delivery
	return out, err
}
