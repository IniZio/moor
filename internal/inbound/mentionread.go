package inbound

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// starting is what a start on a comment's thread reads, made before the transaction that starts it, since that
// transaction holds a connection and each of these reads takes one of its own: the person the comment's writer is linked
// to, and, for a linked writer, the start whole. err is why the writer could not be read.
type starting struct {
	by     domain.Person
	linked bool
	err    error
	// plan is nil until it was read, and stays nil for a writer nobody linked.
	plan *plan
}

// whole is true when st holds all a start on the thread reads.
func (st *starting) whole() bool {
	return st != nil && (st.err != nil || !st.linked || st.plan != nil)
}

// plan is the start of a thread's task for a linked writer, its number taken: the saved task's event, with rest as its
// first message, else the prompt start; and the task config with each read the start makes done. err is why the start
// could not be read, which the transaction words as a refusal when it is one.
type plan struct {
	saved  *task.EventInput
	rest   string
	prompt task.StartInput
	tasks  task.Config
	err    error
}

// readStart reads what st lacks of a start on the comment's thread.
func (s *Service) readStart(ctx context.Context, in domain.Inbound, st *starting) *starting {
	if st == nil {
		w := s.writer(ctx, *in.Comment)
		st = &w
	}
	if !st.whole() {
		p := s.plan(ctx, *in.Comment, in.Source, st.by)
		st.plan = &p
	}
	return st
}

// mentionAhead reads the start of the comment's thread, with no transaction open, when its row as it is now holds no task,
// so the transaction that claims the thread starts its task at once. A thread that changes before the claim is routed
// again from the row the transaction sees; a read that fails here fails in the transaction, which names it.
func (s *Service) mentionAhead(ctx context.Context, in domain.Inbound, st *starting) *starting {
	if s.d.Threads == nil || st.whole() {
		return st
	}
	c := in.Comment
	th, found, err := s.d.Threads.Thread(ctx, c.ThreadKey(in.Source))
	if err != nil || (found && th.Task != "") {
		return st
	}
	if _, opened, err := s.d.Threads.PullOpener(ctx, c.Repo, c.Number); err != nil || opened {
		return st
	}
	return s.readStart(ctx, in, st)
}

// writer reads who the comment's writer's account is linked to.
func (s *Service) writer(ctx context.Context, c domain.Comment) starting {
	var st starting
	st.by, st.linked, st.err = s.d.People.PersonOf(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: strconv.FormatInt(c.AuthorID, 10)})
	if st.err != nil {
		st.err = fmt.Errorf("read who wrote the comment: %w", st.err)
	}
	return st
}

// plan reads the start of the comment's thread for by: the saved task the comment begins with the name of, with the rest
// as its first message, else a prompt task whose prompt is the comment.
func (s *Service) plan(ctx context.Context, c domain.Comment, source domain.EventSource, by domain.Person) plan {
	id, err := s.d.Numbers.NextTaskID(ctx)
	if err != nil {
		return plan{err: fmt.Errorf("task number: %w", err)}
	}
	saved, err := s.savedOn(ctx, c.Repo)
	if err != nil {
		return plan{err: err}
	}
	names := make([]domain.SpecName, len(saved))
	for i, f := range saved {
		names[i] = f.Spec.Name
	}
	if name, rest, ok := domain.PickSaved(c.Ask, names); ok {
		return s.planSaved(ctx, c, by, id, saved[slices.Index(names, name)], rest)
	}
	ref, _, err := s.checkout(ctx, c)
	if err != nil {
		return plan{err: err}
	}
	said := c.Heard(source)
	said.Text = c.Ask
	in := task.StartInput{ID: id, Repo: c.Repo, By: by, RepoDefault: true, Ref: ref, Prompt: said.Line(), Said: &said}
	return plan{prompt: in, tasks: s.pinned(ctx, c.Repo, by, id, "")}
}

// planSaved reads the start of the saved task file on the comment's thread, as a Run by by on the pull request or the
// repository.
func (s *Service) planSaved(ctx context.Context, c domain.Comment, by domain.Person, id domain.TaskID, file domain.SpecFile, rest string) plan {
	occ, err := s.threadEvent(ctx, file, c)
	if err != nil {
		return plan{err: err}
	}
	ev, err := s.eventStart(ctx, file, runKind{}, occ, by, domain.Sight{})
	if err != nil {
		return plan{err: err}
	}
	s.number(&ev, id, runKind{})
	return plan{saved: &ev, rest: rest, tasks: s.pinned(ctx, c.Repo, by, id, ev.Harness)}
}

// pinned is the task config with each read a start of task id for by on repo makes done now: the harness pick, by's key
// for the harness the task runs, named or else picked for id, the access the repository's settings give prompts, and
// Admit. Each answers in the transaction as it answered here, an error too.
func (s *Service) pinned(ctx context.Context, repo domain.Repo, by domain.Person, id domain.TaskID, named string) task.Config {
	cfg := s.d.Config
	harness := pinHarnesses(ctx, &cfg, id, named)
	if own := cfg.OwnKey; own != nil {
		err := own(ctx, by, harness)
		cfg.OwnKey = func(context.Context, domain.Person, string) error { return err }
	}
	if admit := cfg.Admit; admit != nil {
		err := admit(ctx, repo)
		cfg.Admit = func(context.Context, domain.Repo) error { return err }
	}
	if forge := cfg.PromptForge; forge != nil {
		grants, version, err := forge(ctx, repo)
		cfg.PromptForge = func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) { return grants, version, err }
	}
	return cfg
}

// pinHarnesses reads cfg's harness pick once into cfg and gives the harness task id runs: named, else the pick's.
func pinHarnesses(ctx context.Context, cfg *task.Config, id domain.TaskID, named string) string {
	if named != "" || cfg.Harnesses == nil {
		return cmp.Or(named, domain.DefaultHarness)
	}
	pick, err := cfg.Harnesses(ctx)
	cfg.Harnesses = func(context.Context) (domain.Harnesses, error) { return pick, err } //nolint:wrapcheck // answers as the settings did
	if err != nil {
		return domain.DefaultHarness
	}
	harness, _ := pick(id)
	return harness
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
