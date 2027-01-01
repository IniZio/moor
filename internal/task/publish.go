package task

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/IniZio/moor/internal/domain"
)

// EntryURLVersion in a publish's EntryURL stands for the number of the version the publish makes, which only the task
// knows.
const EntryURLVersion = "{version}"

// PublishInput is one publish call. Summary is the optional Markdown the answer shows beside the line, as the agent
// wrote it. Digest names the page's content. Page is the page itself, kept with the version when the portal serves it,
// and empty when the page lives at EntryURL elsewhere.
type PublishInput struct {
	// Output names the output this is a version of, empty for the main one, which is the one the task published first.
	Output   string
	Line     string
	Summary  string
	EntryURL string
	Digest   string
	Page     []byte
	// Report says Summary is the markdown of the page itself, of any size the page may have. The text kept of it is cut to
	// domain.MaxKeptReportChars, ending with a line that links the page.
	Report bool
	// Manifest lists the files of a page published to the blob store, which must hold each before the publish.
	Manifest *domain.ResultManifest
	// Withdraw lists earlier versions this one takes back, each with the one line that says why.
	Withdraw []domain.Withdrawal
	// Words are the task's result words, which its case tables must use; none stands for the defaults. They are used
	// only when nothing is declared.
	Words domain.ResultWords
	// Declared is what the task's saved task says its outputs are. When it declares any, a publish must fit one of them,
	// and the check column's words, not Words, count its rows.
	Declared domain.Declared
	// included are the declared tables the report includes, as checking the publish read them.
	included []domain.Included
}

// DeliveredInput says the bridge posted the delivery for Version.
type DeliveredInput struct {
	Target     string
	ExternalID string
	Version    int
	URL        string
}

// Publish records a result version. The same digest again is the same version, and reports the
// effect that version still owes. A task with a review prompt does not accept the first version:
// the result is accepted on the next publish, or, for a task a publish ends, when the turn that published it ends. Once the withdrawal is saved, the blobs of the versions in.Withdraw names
// that no standing version names are deleted. A failed delete leaves blobs no route serves; the same publish again, or
// any later one that names the same version, deletes them.
func (s *Service) Publish(ctx context.Context, id domain.TaskID, in PublishInput) (Outcome, error) {
	in, err := s.checkPublish(ctx, id, in)
	if err != nil {
		return Outcome{}, err
	}
	var drop []string
	out, err := s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		versions, err := s.store.Versions(ctx, id)
		if err != nil {
			return decision{}, fmt.Errorf("load versions of %s: %w", id, err)
		}
		t, reopened, err := s.reopenOnInput(ctx, e, t)
		if err != nil {
			return decision{}, err
		}
		d, err := e.publish(t, versions, in)
		d.rows = append(reopened, d.rows...)
		drop = withdrawnBlobs(id, versions, in.Withdraw, d)
		return d, err
	})
	if errors.Is(err, domain.ErrIdleSlotGivenUp) {
		_, slotErr := s.WantSlot(ctx, id)
		return out, errors.Join(err, slotErr)
	}
	if err != nil {
		return out, err
	}
	for _, key := range drop {
		if err := s.cfg.Blobs.Delete(ctx, key); err != nil {
			return out, fmt.Errorf("task %s: delete the withdrawn file %s: %w", id, key, err)
		}
	}
	return out, nil
}

// checkPublish gives in with its summary cleaned and its case tables counted, or says how it is no publish.
func (s *Service) checkPublish(ctx context.Context, id domain.TaskID, in PublishInput) (PublishInput, error) {
	if in.Digest == "" || in.EntryURL == "" || (in.Manifest != nil && len(in.Page) != 0) {
		return in, fmt.Errorf("%w: a publish needs a digest, an entry url, and a page or a manifest", ErrBadInput)
	}
	if err := domain.CheckOutputName(in.Output); err != nil {
		return in, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	if !in.Declared.None() {
		return s.checkDeclared(ctx, id, in)
	}
	cleaner, subject := domain.CleanSummary, "summary"
	if in.Report {
		cleaner, subject = domain.CleanReport, "report"
	}
	clean, err := cleaner(in.Summary)
	if err == nil {
		err = domain.CheckCases(clean, subject, in.Words)
	}
	if err != nil {
		return in, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	in.Summary = domain.CountCases(clean, in.Words)
	if in.Manifest != nil {
		return in, s.held(ctx, id, *in.Manifest)
	}
	return in, nil
}

// withdrawnBlobs lists the blobs of the versions asked names that no version standing once d is saved still names.
func withdrawnBlobs(id domain.TaskID, versions []domain.ResultVersion, asked []domain.Withdrawal, d decision) []string {
	if d.result != nil {
		versions = append(append(slices.Clone(versions), *d.result), d.included...)
	}
	names := func(ws []domain.Withdrawal, v domain.ResultVersion) bool {
		return slices.ContainsFunc(ws, func(w domain.Withdrawal) bool { return w.Version == v.N })
	}
	var gone, standing []domain.ResultVersion
	for _, v := range versions {
		switch {
		case v.WithdrawnBy == 0 && !names(d.withdraw, v):
			standing = append(standing, v)
		case names(asked, v):
			gone = append(gone, v)
		}
	}
	return domain.ResultBlobs(id, gone, standing)
}

// held checks that the blob store holds every file of m as m describes it.
func (s *Service) held(ctx context.Context, id domain.TaskID, m domain.ResultManifest) error {
	if err := m.Check(); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	checks, ctx := errgroup.WithContext(ctx)
	checks.SetLimit(domain.BlobsAtOnce)
	for _, f := range m.Files {
		checks.Go(func() error { return s.holds(ctx, id, f) })
	}
	return checks.Wait() //nolint:wrapcheck // holds says which file and why
}

func (s *Service) holds(ctx context.Context, id domain.TaskID, f domain.ResultFile) error {
	got, err := s.cfg.Blobs.Head(ctx, domain.ResultBlobKey(id, f.Sum))
	switch {
	case errors.Is(err, domain.ErrBlobAbsent):
		return fmt.Errorf("%w: %s is not in the blob store", ErrBadInput, f.Path)
	case err != nil:
		return fmt.Errorf("task %s: read %s from the blob store: %w", id, f.Path, err)
	case got.Size != f.Size || (got.Sum != nil && *got.Sum != f.Sum):
		return fmt.Errorf("%w: the blob store holds %d bytes for %s, not the %d bytes of sha256 %s", ErrBadInput, got.Size, f.Path, f.Size, f.Sum)
	}
	return nil
}

// publish makes the next version. The main output moves the task on; a version of any other is kept beside it, in a state
// that takes a publish or while the main one is being posted, and moves nothing. A task that waits on a person's ask keeps
// any version and waits on, as the ask is still open: its agent works in a turn a message began, or after it asked.
func (e env) publish(t domain.Task, versions []domain.ResultVersion, in PublishInput) (decision, error) {
	latest := newestMain(versions)
	if i := slices.IndexFunc(versions, func(v domain.ResultVersion) bool { return v.Digest == in.Digest }); i >= 0 {
		return decision{task: t, effects: e.owed(t, versions[i], latest)}, nil
	}
	t, woke, err := e.awake(t)
	if err != nil {
		return decision{}, err
	}
	n, output := len(versions)+1, domain.OutputNamed(versions, in.Output)
	main := n == 1 || output == versions[0].Output
	withdraw, err := withdrawals(t.ID, versions, output, in.Withdraw)
	if err != nil {
		return decision{}, err
	}
	v := newVersion(t.ID, n, output, in, e.now)
	included := includedVersions(versions, v, in)
	kept := decision{task: t, rows: append(woke, publishedRows(versions, v, included, in, withdraw)...), result: &v, included: included, page: in.Page, withdraw: withdraw}
	if !main || t.State == domain.Waiting || (t.ReviewPrompt != "" && n == 1) || e.holdsForReview(t) {
		kept.effects = e.owed(t, v, max(latest, 1))
		return kept, e.takes(t, main)
	}
	next, rows, err := e.move(t, domain.Published, publishedReason(v.N))
	if err != nil {
		return decision{}, err
	}
	kept.task, kept.rows, kept.effects = next, append(kept.rows, rows...), e.owed(next, v, v.N)
	return kept, nil
}

// holdsForReview tells a running task with a review prompt that a publish would end: it keeps each version its agent
// publishes, and the end of the turn or the session accepts the newest, so the agent may still edit its page in the
// review turn.
func (e env) holdsForReview(t domain.Task) bool {
	if t.State != domain.Running || t.ReviewPrompt == "" {
		return false
	}
	to, err := t.NextOn(e.flow(t), domain.Published)
	return err == nil && to == domain.Done
}

func publishedReason(n int) string { return fmt.Sprintf("published version %d", n) }

// awake runs an idle thread's task whose agent publishes: only a working agent publishes, as in a turn too short for the
// runner to report it working. One that gave up its slot takes no publish until the slot is back, which the publish asks for.
func (e env) awake(t domain.Task) (domain.Task, []row, error) {
	if t.Idle() && t.HoldsNoSlot() {
		return t, nil, fmt.Errorf("task %s: %w", t.ID, domain.ErrIdleSlotGivenUp)
	}
	if t.State != domain.Waiting || t.Awaits != domain.AwaitsIdle {
		return t, nil, nil
	}
	return e.move(t, domain.Steered, domain.ReasonWorking)
}

// takes says why t takes no publish that leaves its state as it is. The main output may be on its way to the source
// while another is published.
func (e env) takes(t domain.Task, main bool) error {
	if !main && t.State == domain.Delivering {
		return nil
	}
	if _, err := t.NextOn(e.flow(t), domain.Published); err != nil {
		return fmt.Errorf("task %s: %w", t.ID, err)
	}
	return nil
}

// newestMain is the number of the newest version of the main output, zero for none.
func newestMain(versions []domain.ResultVersion) int {
	own := domain.MainVersions(versions)
	if len(own) == 0 {
		return 0
	}
	return own[len(own)-1].N
}

// withdrawals checks that each names an earlier version of output and says why, and leaves out a version already withdrawn,
// so the new version's row lists only what it took back.
func withdrawals(id domain.TaskID, versions []domain.ResultVersion, output string, ws []domain.Withdrawal) ([]domain.Withdrawal, error) {
	var out []domain.Withdrawal
	for _, w := range ws {
		w.Reason = strings.TrimSpace(w.Reason)
		switch {
		case w.Version < 1 || w.Version > len(versions):
			return nil, fmt.Errorf("task %s: %w: version %d is no earlier version to withdraw", id, ErrBadInput, w.Version)
		case versions[w.Version-1].Output != output:
			return nil, fmt.Errorf("task %s: %w: version %d is of the output %q, and only a new version of that one withdraws it", id, ErrBadInput, w.Version, versions[w.Version-1].Output)
		case w.Reason == "" || strings.ContainsAny(w.Reason, "\r\n"):
			return nil, fmt.Errorf("task %s: %w: withdrawing version %d needs one line that says why", id, ErrBadInput, w.Version)
		case versions[w.Version-1].WithdrawnBy != 0 || slices.ContainsFunc(out, func(o domain.Withdrawal) bool { return o.Version == w.Version }):
			continue
		}
		out = append(out, w)
	}
	return out, nil
}

// owed derives the effect of version v from the state alone: a delivery while delivering, or the
// review turn while the first version waits for it.
func (e env) owed(t domain.Task, v domain.ResultVersion, latest int) []Effect {
	if v.N != latest {
		return nil
	}
	fx := Effect{Task: t.ID, Runner: t.Runner, Run: t.Run, Gen: t.Gen, Version: v.N}
	switch {
	case t.State == domain.Delivering:
		fx.Kind = Deliver
	case t.State == domain.Running && v.N == 1 && t.ReviewPrompt != "":
		fx.Kind = SendReviewTurn
	default:
		return nil
	}
	return []Effect{fx}
}

// Delivered ends a delivery. A delivery for any version but the newest is refused as stale.
func (s *Service) Delivered(ctx context.Context, id domain.TaskID, in DeliveredInput) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if err := s.checkNewest(ctx, t, in.Version); err != nil {
			return decision{}, err
		}
		d, err := e.run(t, op{signal: domain.Delivered, settled: []domain.State{domain.Done}, reason: fmt.Sprintf("delivered version %d", in.Version)})
		if err != nil || len(d.rows) == 0 {
			return d, err
		}
		delivered := row{domain.KindDelivered, domain.DeliveredData{Target: in.Target, ExternalID: in.ExternalID, Version: in.Version, URL: in.URL}}
		d.rows = append([]row{delivered}, d.rows...)
		return d, nil
	})
}

func (s *Service) checkNewest(ctx context.Context, t domain.Task, version int) error {
	unposted, err := Unposted(ctx, s.store, t)
	switch {
	case err != nil:
		return err
	case t.State == domain.Failed && !unposted:
		return fmt.Errorf("task %s: %w: it failed for another reason than its delivery", t.ID, domain.ErrRefused)
	case t.State != domain.Delivering && !unposted:
		return nil
	}
	versions, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	if newest := newestMain(versions); version != newest {
		return fmt.Errorf("task %s: %w: delivered version %d, newest is %d", t.ID, domain.ErrRefused, version, newest)
	}
	return nil
}

// ReviewFailed fails a task whose review prompt was claimed and could not be typed, with why. Nobody asks again, so
// the second publish it waits for would never come.
func (s *Service) ReviewFailed(ctx context.Context, id domain.TaskID, reason string) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.SessionEnded, settled: ended, reason: "the review prompt was not typed: " + reason})
	})
}

// ReviewTurn claims the review turn of a task whose first version waits for it. It records the turn as a note and
// reports it as an effect to the one caller that recorded it: the write checks the task's version under a row lock, so
// when two replicas ask at once the second finds the note and is owed nothing. The turn is at most once. A caller that
// claimed it and could not type it must say so with an error row, because nobody asks again.
func (s *Service) ReviewTurn(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		owed, err := s.reviewOwed(ctx, t)
		if err != nil || !owed {
			return decision{task: t}, err
		}
		if _, err := t.NextOn(e.flow(t), domain.ReviewSent); err != nil {
			return decision{}, fmt.Errorf("task %s: %w", id, err)
		}
		fx := Effect{Kind: SendReviewTurn, Task: t.ID, Runner: t.Runner, Run: t.Run, Gen: t.Gen, Version: 1}
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.PhaseReview}}}, effects: []Effect{fx}}, nil
	})
}

const reviewWait = 30 * time.Second

// ReviewAgain settles a review prompt that was typed to an agent between turns, which started none for reviewWait: the
// first time the prompt is owed once more, the second the task fails.
func (s *Service) ReviewAgain(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		sent, untaken, err := s.reviewUntaken(ctx, t)
		if err != nil || !untaken {
			return decision{task: t}, err
		}
		since, err := s.lastBlockAfter(ctx, id, sent)
		if err != nil || e.now.Sub(since) < reviewWait {
			return decision{task: t}, err
		}
		again := domain.NoteText(domain.PhaseReview, domain.ReviewAgain)
		twice, err := s.store.HasNote(ctx, id, again)
		if err != nil {
			return decision{}, fmt.Errorf("look for the review note of %s: %w", id, err)
		}
		if twice {
			return e.run(t, op{signal: domain.SessionEnded, settled: ended, reason: "the agent did not take the review prompt: it was typed twice and no turn started"})
		}
		fx := Effect{Kind: SendReviewTurn, Task: t.ID, Runner: t.Runner, Run: t.Run, Gen: t.Gen, Version: 1}
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: again}}}, effects: []Effect{fx}}, nil
	})
}

// lastBlockAfter is when a dialog last showed or went after the row, or the row's own time: typing waits behind one.
func (s *Service) lastBlockAfter(ctx context.Context, id domain.TaskID, r domain.EventRow) (time.Time, error) {
	block, _, err := s.store.NewestNote(ctx, id, domain.PhaseNeedsPerson)
	if err != nil || block.Seq < r.Seq {
		return r.At, wrapIf("look for the block of "+string(id), err)
	}
	return block.At, nil
}

func (s *Service) reviewUntaken(ctx context.Context, t domain.Task) (domain.EventRow, bool, error) {
	waits, err := s.awaitsReview(ctx, t)
	if err != nil || !waits {
		return domain.EventRow{}, false, err
	}
	sent, found, err := s.store.NewestNote(ctx, t.ID, domain.PhaseReview)
	if err != nil || !found {
		return sent, false, wrapIf("look for the review note of "+string(t.ID), err)
	}
	for _, phase := range []string{domain.PhaseReviewStarted, domain.PhaseTurn} {
		turn, found, err := s.store.NewestNote(ctx, t.ID, phase)
		if err != nil || (found && turn.Seq > sent.Seq) {
			return sent, false, wrapIf("look for a turn of "+string(t.ID), err)
		}
	}
	return sent, true, nil
}

func (s *Service) reviewStarted(ctx context.Context, t domain.Task) (decision, error) {
	_, untaken, err := s.reviewUntaken(ctx, t)
	if err != nil || !untaken {
		return decision{task: t}, err
	}
	return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.PhaseReviewStarted}}}}, nil
}

func (s *Service) awaitsReview(ctx context.Context, t domain.Task) (bool, error) {
	if t.ReviewPrompt == "" || t.State != domain.Running {
		return false, nil
	}
	versions, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	return len(domain.MainVersions(versions)) == 1, nil
}

// reviewOwed is true while a task that awaits its review has not been sent the prompt.
func (s *Service) reviewOwed(ctx context.Context, t domain.Task) (bool, error) {
	waits, err := s.awaitsReview(ctx, t)
	if err != nil || !waits {
		return false, err
	}
	sent, err := s.store.HasNote(ctx, t.ID, domain.PhaseReview)
	if err != nil {
		return false, fmt.Errorf("look for the review note of %s: %w", t.ID, err)
	}
	return !sent, nil
}
