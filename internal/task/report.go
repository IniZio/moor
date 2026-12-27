package task

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

// ReportKind is what a runner tells the portal about a task's parts.
type ReportKind uint8

const (
	// SlotTaken says a host took the task. Runner names the host. It starts a new run.
	SlotTaken ReportKind = iota + 1
	// PartsUp says the task's parts are up. Text lists only the ones that started: a start with no Box has none to list.
	PartsUp
	PartFailed
	HarnessExited
	BoxRecreated
	// Noted is a step the runner took, such as the desk coming up. Text is the note, as domain.NoteText makes it.
	Noted
	// PartLost says a container of the running task exited or is gone. Text names which, and how it ended.
	PartLost
	// TurnEnded says the agent finished turn number Turn and waits for input. Text is why, for a turn that failed.
	TurnEnded
	// BoxMoved says the task's Box is now in state Box. Text is why, such as the reason a start failed.
	BoxMoved
	// Working says the agent is working on a turn.
	Working
	// Blocked says the agent shows a dialog or a prompt only a person can answer. Text is the screen's last lines, and an
	// empty one says the agent is ready again.
	Blocked
	// StartsEnded says every task a waiting task started has ended and its machine gave it a slot again.
	StartsEnded
	// SlotBack says the machine of a task that gave up its slot and wants it back has given it one.
	SlotBack
)

// Report is one runner message. Run fences it: a report for an older run is refused, not applied.
type Report struct {
	Kind       ReportKind
	Run        int64
	Gen        int64
	Runner     domain.RunnerID
	Text       string
	HomeCommit string
	Turn       int64
	Box        domain.BoxState
	BoxName    domain.BoxName
}

// reports decide on the task alone. storeReports also read what the store holds of it.
var (
	reports = map[ReportKind]func(env, domain.Task, Report) (decision, error){
		SlotTaken:    env.slotTaken,
		PartsUp:      env.partsUp,
		PartFailed:   env.partFailed,
		BoxRecreated: env.boxRecreated,
		PartLost:     env.partLost,
		BoxMoved:     env.boxMoved,
		StartsEnded:  env.startsEnded,
		SlotBack:     env.slotBack,
	}
	storeReports = map[ReportKind]func(*Service, context.Context, env, domain.Task, Report) (decision, error){
		HarnessExited: (*Service).harnessExited,
		Noted:         (*Service).noted,
		TurnEnded:     (*Service).turnHeard,
		Working:       (*Service).working,
		Blocked:       (*Service).blocked,
	}
)

// Report records a runner report. A repeat of one already recorded changes nothing.
func (s *Service) Report(ctx context.Context, id domain.TaskID, r Report) (Outcome, error) {
	if !r.valid() {
		return Outcome{}, fmt.Errorf("%w: report kind %d with runner %q and text %q", ErrBadInput, r.Kind, r.Runner, r.Text)
	}
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if r.Kind != SlotTaken && r.Run != t.Run {
			return decision{}, fmt.Errorf("task %s: %w: run %d, now %d", id, ErrStaleReport, r.Run, t.Run)
		}
		if handle, ok := storeReports[r.Kind]; ok {
			return handle(s, ctx, e, t, r)
		}
		return reports[r.Kind](e, t, r)
	})
}

func (r Report) valid() bool {
	_, plain := reports[r.Kind]
	_, reads := storeReports[r.Kind]
	switch {
	case !plain && !reads:
		return false
	case r.Kind == SlotTaken:
		return r.Runner != ""
	case r.Kind == Noted, r.Kind == PartLost:
		return r.Text != ""
	case r.Kind == TurnEnded:
		return r.Turn > 0
	case r.Kind == BoxMoved:
		return r.Box.Valid()
	}
	return true
}

func (e env) slotTaken(t domain.Task, r Report) (decision, error) {
	if t.State != domain.Queued && t.Runner == r.Runner {
		return decision{task: t}, nil
	}
	if t.Prepare != nil && t.Prepare.Machine != r.Runner {
		return decision{}, fmt.Errorf("task %s: %w: it prepares machine %s", t.ID, domain.ErrRefused, t.Prepare.Machine)
	}
	d, err := e.run(t, op{signal: domain.SlotFree, reason: "slot taken on " + string(r.Runner)})
	d.task.Runner = r.Runner
	d.task.Run = t.Run + 1
	return d, err
}

func (e env) partsUp(t domain.Task, r Report) (decision, error) {
	return e.run(t, op{
		signal: domain.PartsUp, settled: []domain.State{domain.Running, domain.Delivering, domain.Done},
		reason: orText(r.Text, "started"),
	})
}

func (e env) partFailed(t domain.Task, r Report) (decision, error) {
	return e.run(t, op{signal: domain.PartFailed, settled: []domain.State{domain.Failed}, reason: orText(r.Text, "a part did not start")})
}

// ended are the states past running, where a session that stops changes nothing.
var ended = []domain.State{domain.Delivering, domain.Done, domain.Failed, domain.Unanswered, domain.Superseded, domain.Cancelled}

// harnessExited is settled in every state past running, since a session ends normally after a publish. A session
// that ends while the first version waits for its review accepts that version, as the publish after the review would
// have: the result is there and nothing more is coming.
func (s *Service) harnessExited(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	if t.State == domain.Running && t.ReviewPrompt != "" {
		versions, err := s.store.Versions(ctx, t.ID)
		if err != nil {
			return decision{}, fmt.Errorf("load versions of %s: %w", t.ID, err)
		}
		versions = domain.MainVersions(versions)
		if len(versions) == 1 {
			return e.accept(t, versions[0], "session ended after the first version", sessionOver)
		}
	}
	if t.State == domain.Delivering {
		return s.noteAgent(ctx, t, true)
	}
	return e.run(t, op{
		signal:  domain.SessionEnded,
		settled: ended,
		reason:  orText(r.Text, "session ended with nothing published"),
	})
}

// turnEnded notes each turn of a task with a session once, so a line heard again, such as the one from before a
// steer, changes nothing. A new turn's end returns a reopened task to done, with the result it holds and its keep
// window started again. A running task with no version, or whose first version waits for its review, is on its
// first run, which ends on its publish. A first-run turn that ends with an error before any publish fails the task
// with the agent's reason, since nothing wakes a stopped agent; one that ends without an error waits to be woken, which a free prompt does for domain.IdleDone before it is done. One
// that ends with an error while the first version waits for its review accepts that version, as harnessExited does, and so
// does the review turn's end with no new version.
func (s *Service) turnEnded(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	if t.State != domain.Running && t.State != domain.Delivering && t.State != domain.Done {
		return decision{task: t}, nil
	}
	text := turnText(r)
	have, err := s.store.HasNote(ctx, t.ID, text)
	if err != nil {
		return decision{}, fmt.Errorf("look for the turn note of %s: %w", t.ID, err)
	}
	if have {
		return s.turnHeardAgain(ctx, e, t, text)
	}
	turn := row{domain.KindNote, domain.NoteData{Text: text}}
	t, reopened, err := s.reopenOnInput(ctx, e, t)
	if err != nil {
		return decision{}, err
	}
	noted := decision{task: t, rows: append(reopened, turn)}
	if t.State != domain.Running {
		return noted, nil
	}
	versions, fresh, waits, err := s.turnVersions(ctx, t)
	if err != nil {
		return decision{}, err
	}
	reason, stands, err := s.firstStands(ctx, t.ID, waits, r)
	if err != nil {
		return decision{}, err
	}
	var d decision
	switch o, moves := turnMove(waits, len(versions), fresh, r); {
	case stands:
		d, err = e.accept(t, versions[0], reason, turn)
		d.rows = append(reopened, d.rows...)
		return d, err
	case moves:
		d, err = e.run(t, o)
	case len(versions) == 0 && t.Spec == nil && e.flow(t) == domain.Plain:
		noted.task.IdleUntil = e.now.Add(domain.IdleDone)
		return noted, nil
	default:
		return noted, nil
	}
	d.rows = append(noted.rows, d.rows...)
	return d, err
}

// firstWaits tells whether the first version of t, which holds n main versions, waits for its review: t runs with a
// review step on its one version and was never delivering or done. Accepting that version moves a task to one of those,
// and so does a person's end, so a task that left the wait, as a reopened one has, never waits again.
func (s *Service) firstWaits(ctx context.Context, t domain.Task, n int) (bool, error) {
	if t.ReviewPrompt == "" || t.State != domain.Running || n != 1 {
		return false, nil
	}
	for _, past := range []domain.State{domain.Delivering, domain.Done} {
		match, err := json.Marshal(map[string]string{"to": past.String()})
		if err != nil {
			return false, fmt.Errorf("match the state rows of %s: %w", t.ID, err)
		}
		left, err := s.store.HasRow(ctx, t.ID, domain.KindState, match)
		if err != nil || left {
			return false, wrapIf("look for the state rows of "+string(t.ID), err)
		}
	}
	return true, nil
}

// firstStands tells whether a turn's end leaves the first version of task id, which waits for its review when waits
// says so, to stand, and why. A turn that ends with an error does, as nothing wakes a stopped agent. So does any turn
// that ends after the review prompt went in: the prompt goes in only between turns, so that turn is the review turn, and
// it ended with no new version.
func (s *Service) firstStands(ctx context.Context, id domain.TaskID, waits bool, r Report) (string, bool, error) {
	switch {
	case !waits:
		return "", false, nil
	case r.Text != "":
		return "agent stopped after the first version: " + r.Text, true, nil
	}
	sent, err := s.store.HasNote(ctx, id, domain.PhaseReview)
	return domain.ReasonReviewedInSession, sent, wrapIf("look for the review note of "+string(id), err)
}

// turnHeardAgain is a turn's end heard once more, as the runner tells a session's last line again to each replica that
// opens its watch. It changes nothing, unless it ends the review turn of a task whose first version still waits for it:
// a portal before this one noted that end without moving the task, and the replica that hears it now does.
func (s *Service) turnHeardAgain(ctx context.Context, e env, t domain.Task, text string) (decision, error) {
	if t.State != domain.Running || t.ReviewPrompt == "" {
		return decision{task: t}, nil
	}
	versions, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return decision{}, fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	versions = domain.MainVersions(versions)
	waits, err := s.firstWaits(ctx, t, len(versions))
	if err != nil || !waits {
		return decision{task: t}, err
	}
	over, err := s.reviewTurnOver(ctx, t.ID, text)
	if err != nil || !over {
		return decision{task: t}, err
	}
	return e.accept(t, versions[0], domain.ReasonReviewedInSession)
}

// reviewTurnOver tells whether the turn end noted as text, heard again, ends the review turn: its note follows the
// review prompt, or the agent started a turn on the prompt. A turn that left shells running ends with the number of the
// turn before it, so its note is the earlier turn's.
func (s *Service) reviewTurnOver(ctx context.Context, id domain.TaskID, text string) (bool, error) {
	sent, found, err := s.store.NewestNote(ctx, id, domain.PhaseReview)
	if err != nil || !found {
		return false, wrapIf("look for the review note of "+string(id), err)
	}
	turn, _, err := s.store.NewestNote(ctx, id, domain.PhaseTurn)
	if err != nil {
		return false, fmt.Errorf("look for the turn note of %s: %w", id, err)
	}
	started, found, err := s.store.NewestNote(ctx, id, domain.PhaseReviewStarted)
	if err != nil {
		return false, fmt.Errorf("look for the review turn of %s: %w", id, err)
	}
	return (found && started.Seq > sent.Seq) || (turn.Seq > sent.Seq && isNote(turn, text)), nil
}

func isNote(r domain.EventRow, text string) bool {
	var n domain.NoteData
	return json.Unmarshal(r.Data, &n) == nil && n.Text == text
}

// turnVersions loads the main versions of task t, and tells whether it published a version of any output after its
// previous turn ended, or at all when no turn ended before, and whether its first version waits for its review.
func (s *Service) turnVersions(ctx context.Context, t domain.Task) (main []domain.ResultVersion, fresh, waits bool, err error) {
	all, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return nil, false, false, fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	prev, found, err := s.store.NewestNote(ctx, t.ID, domain.PhaseTurn)
	if err != nil {
		return nil, false, false, fmt.Errorf("look for the previous turn of %s: %w", t.ID, err)
	}
	fresh = slices.ContainsFunc(all, func(v domain.ResultVersion) bool { return !found || v.PublishedAt.After(prev.At) })
	main = domain.MainVersions(all)
	waits, err = s.firstWaits(ctx, t, len(main))
	return main, fresh, waits, err
}

// turnText is the note of the turn r ends: its number, then the agent's reason for one that failed. A run after the first,
// as a reopened task's start makes, counts its turns from one again in a new session, so its notes name the run.
func turnText(r Report) string {
	detail := strconv.FormatInt(r.Turn, 10)
	if r.Run > 1 {
		detail += " of run " + strconv.FormatInt(r.Run, 10)
	}
	if r.Text != "" {
		detail += ", " + r.Text
	}
	return domain.NoteText(domain.PhaseTurn, detail)
}

// turnMove is what a turn end does to a running task that holds n main versions, and false when it leaves it running,
// as it does while its first version waits for its review, which waits says. A turn that published only another
// output, which fresh says, ends with a reason that says so.
func turnMove(waits bool, n int, fresh bool, r Report) (op, bool) {
	switch {
	case n == 0 && r.Text != "":
		return op{signal: domain.SessionEnded, reason: "agent stopped: " + r.Text}, true
	case n == 0, waits:
		return op{}, false
	}
	if fresh {
		return op{signal: domain.TurnEnded, reason: domain.ReasonAnsweredNewOutput}, true
	}
	return op{signal: domain.TurnEnded, reason: domain.ReasonAnsweredInSession}, true
}

// accept moves a task that holds version v as if the publish that made it had been accepted. The row that says the agent
// stopped follows the move, so the delivery reads as one no publish will make.
func (e env) accept(t domain.Task, v domain.ResultVersion, reason string, stopped ...row) (decision, error) {
	next, rows, err := e.move(t, domain.Published, reason)
	if err != nil {
		return decision{}, err
	}
	return decision{task: next, rows: append(rows, stopped...), effects: e.owed(next, v, v.N)}, nil
}

// noted records one runner note, once. The runner sends its notes again when its watch reopens, so a note the
// task already has is a repeat. A done task takes notes too, since its Box stops and starts while it is kept.
func (s *Service) noted(ctx context.Context, _ env, t domain.Task, r Report) (decision, error) {
	if !t.State.Live() && t.State != domain.Done {
		return decision{}, fmt.Errorf("task %s: %w: a note needs a task that lives, not one that is %s", t.ID, domain.ErrRefused, t.State)
	}
	have, err := s.store.HasRunNote(ctx, t.ID, r.Text)
	if err != nil {
		return decision{}, fmt.Errorf("look for the note of %s: %w", t.ID, err)
	}
	if have {
		return decision{task: t}, nil
	}
	return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: r.Text}}}}, nil
}

func (e env) partLost(t domain.Task, r Report) (decision, error) {
	return e.run(t, op{signal: domain.PartLost, settled: []domain.State{domain.Failed}, reason: r.Text})
}

func (e env) boxRecreated(t domain.Task, r Report) (decision, error) {
	if _, err := t.NextOn(e.flow(t), domain.BoxRecreated); err != nil {
		return decision{}, fmt.Errorf("task %s: %w", t.ID, err)
	}
	if r.Gen <= t.Gen {
		return decision{task: t}, nil
	}
	t.Gen = r.Gen
	return decision{task: t, rows: []row{{domain.KindBox, domain.BoxData{Gen: r.Gen, HomeCommit: r.HomeCommit}}}}, nil
}

// boxMoved writes the row, whatever the last one said: the fold of the rows reads the state, so a repeat is harmless.
// A done task takes it too, since its Box stops and starts while it is kept.
func (e env) boxMoved(t domain.Task, r Report) (decision, error) {
	if !t.State.Live() && t.State != domain.Done {
		return decision{}, fmt.Errorf("task %s: %w: a Box moves for a task that lives, not one that is %s", t.ID, domain.ErrRefused, t.State)
	}
	return decision{task: t, rows: []row{{domain.KindBox, domain.BoxData{Name: r.BoxName.Field(), Gen: t.Gen, State: r.Box, Detail: r.Text}}}}, nil
}

func orText(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}
