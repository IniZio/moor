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
	// CommandHeard says a Box command that outlived its call runs or ended, as Command says.
	CommandHeard
	// CommandsLost says the link to the task's runner dropped, so no command it told runs as far as the portal knows.
	CommandsLost
	// CommandTold says the line of Command's end went out to the agent.
	CommandTold
	// Revived says the runner started the exited containers of the task's launch again as they were, and its session.
	Revived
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
	// Command is the command a CommandHeard or CommandTold report tells, its Run the report's.
	Command domain.Command
	// Summary, on a Revived report, is the runner's word that the agent started on the written summary.
	Summary bool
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
		CommandHeard: env.commandHeard,
		CommandsLost: env.commandsLost,
		CommandTold:  env.commandTold,
	}
	storeReports = map[ReportKind]func(*Service, context.Context, env, domain.Task, Report) (decision, error){
		HarnessExited: (*Service).harnessExited,
		Noted:         (*Service).noted,
		TurnEnded:     (*Service).turnHeard,
		Working:       (*Service).working,
		Blocked:       (*Service).blocked,
		Revived:       (*Service).revived,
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
		if place, ok := r.sessionPlace(); ok && e.flow(t) == domain.Threaded {
			return s.inOrder(ctx, e, t, r, place)
		}
		if handle, ok := storeReports[r.Kind]; ok {
			return handle(s, ctx, e, t, r)
		}
		return reports[r.Kind](e, t, r)
	})
}

// sessionPlace is where a report of the agent's session stands in the session's order, as domain.Task.Heard counts it: the
// end of turn n is 2n, and the agent working after n ended turns is 2n+1.
func (r Report) sessionPlace() (int64, bool) {
	place, ok := sessionPlaces[r.Kind]
	if !ok {
		return 0, false
	}
	return place(r.Turn), true
}

// sessionPlaces are the reports of the agent's session, each with where it stands after turn ends counted.
var sessionPlaces = map[ReportKind]func(turns int64) int64{
	TurnEnded: func(n int64) int64 { return 2 * n },
	Working:   func(n int64) int64 { return 2*n + 1 },
}

// inOrder takes a thread's report of its session only when it stands after every one the task took, so the task runs or
// idles as the runner last said, whatever order the reports arrive in. A late or repeated report changes nothing: the
// runner sends the session's level again when its watch opens, and then the edges queued meanwhile.
func (s *Service) inOrder(ctx context.Context, e env, t domain.Task, r Report, place int64) (decision, error) {
	if place <= t.Heard {
		return decision{task: t}, nil
	}
	t.Heard = place
	d, err := storeReports[r.Kind](s, ctx, e, t, r)
	if err != nil {
		return decision{}, err
	}
	d.task.Heard, d.write = place, true
	return d, nil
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
	case r.Kind == CommandHeard:
		_, ok := domain.ParseCommandPhase(string(r.Command.Phase))
		return ok && r.Command.N > 0 && r.Command.Box != ""
	case r.Kind == CommandTold:
		return r.Command.N > 0 && r.Command.Box != ""
	}
	return true
}

func (e env) slotTaken(t domain.Task, r Report) (decision, error) {
	if t.State != domain.Queued && t.Runner == r.Runner {
		return decision{task: t}, nil
	}
	if t.Prepare != nil && t.Prepare.Machine != r.Runner {
		return decision{}, fmt.Errorf("task %s: %w: it prepares host %s", t.ID, domain.ErrRefused, t.Prepare.Machine)
	}
	d, err := e.run(t, op{signal: domain.SlotFree, reason: "slot taken on " + string(r.Runner)})
	d.task.Runner = r.Runner
	d.task.Run = t.Run + 1
	d.task.Heard = 0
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

// harnessExited is settled in every state past running. A session that ends while the first version waits for its
// review accepts that version, as the publish after the review would have: the result is there and nothing more is
// coming. One that ends while a plain or event task holds a version ends it as its turn's end would.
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
	versions, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return decision{}, fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	why, signal := "session ended with nothing published", domain.SessionEnded
	if n := newestMain(versions); n > 0 {
		why = fmt.Sprintf("session ended after version %d", n)
		if f := e.flow(t); t.State == domain.Running && (f == domain.Plain || f == domain.Evented) {
			signal = domain.TurnEnded
		}
	}
	return e.run(t, op{signal: signal, settled: ended, reason: orText(r.Text, why)})
}

// turnEnded notes each turn of a task with a session once, so a line heard again, such as the one from before a
// steer, changes nothing. A new turn's end returns a reopened task to done, with the result it holds and its keep
// window started again. A running task with no version, or whose first version waits for its review, is on its
// first run, which its publish does not end. A first-run turn that ends with an error before any publish fails the task
// with the agent's reason, since nothing wakes a stopped agent; one that ends without an error waits to be woken, which a free prompt does for domain.IdleDone before it is done. One
// that ends with an error while the first version waits for its review accepts that version, as harnessExited does, and
// so does the end of its review turn.
func (s *Service) turnEnded(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
	if t.State != domain.Running && t.State != domain.Delivering && t.State != domain.Done {
		return decision{task: t}, nil
	}
	text := turnText(r)
	have, err := s.repeated(ctx, t, r, text)
	if err != nil || have {
		return decision{task: t}, err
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
	versions, fresh, published, err := s.turnVersions(ctx, t.ID)
	if err != nil {
		return decision{}, err
	}
	var d decision
	switch o, moves := turnMove(t, len(versions), fresh, published, r, e.idles(t)); {
	case t.ReviewPrompt != "" && len(versions) == 1:
		return s.reviewTurnEnd(ctx, e, noted, versions[0], r)
	case moves:
		d, err = s.parkWhenDone(ctx, e)(e.run(t, o))
	case len(versions) == 0 && t.Spec == nil && e.flow(t) == domain.Plain:
		noted.task.IdleUntil = e.now.Add(domain.IdleDone)
		return noted, nil
	default:
		return noted, nil
	}
	d.rows = append(noted.rows, d.rows...)
	return d, err
}

// parkWhenDone makes an idle thread whose named work is all done due to give up its slot now rather than after ParkAfter.
// The sweep parks it, so a message or a turn the session begins first keeps it as it keeps any idle thread.
func (s *Service) parkWhenDone(ctx context.Context, e env) func(decision, error) (decision, error) {
	return func(d decision, err error) (decision, error) {
		if err != nil || d.task.State != domain.Waiting || d.task.Awaits != domain.AwaitsIdle {
			return d, err
		}
		named, err := s.store.NamedTasks(ctx, d.task.ID)
		if err != nil {
			return decision{}, fmt.Errorf("list the named tasks of %s: %w", d.task.ID, err)
		}
		if domain.ParksAtTurnEnd(d.task, named) {
			d.task.IdleUntil = e.now
		}
		return d, nil
	}
}

// repeated tells whether the turn end r was heard before. A review turn can end with the number of the turn before it,
// as Claude Code's does when it left shells running: a note of that number older than the review prompt, with the
// review turn started since and no turn ended since, is not this end's.
func (s *Service) repeated(ctx context.Context, t domain.Task, r Report, text string) (bool, error) {
	have, err := s.store.HasNote(ctx, t.ID, text)
	if err != nil || !have || t.State != domain.Running || t.ReviewPrompt == "" || r.Text != "" {
		return have, wrapIf("look for the turn note of "+string(t.ID), err)
	}
	var seq [3]int64
	for i, phase := range []string{domain.PhaseReview, domain.PhaseReviewStarted, domain.PhaseTurn} {
		row, _, err := s.store.NewestNote(ctx, t.ID, phase)
		if err != nil {
			return false, fmt.Errorf("look for the %s note of %s: %w", phase, t.ID, err)
		}
		seq[i] = row.Seq
	}
	sent, started, turn := seq[0], seq[1], seq[2]
	return sent == 0 || started < sent || turn > sent, nil
}

// reviewTurnEnd settles a turn end while the first version v waits for its review. A turn that ended with an error, or
// the review turn, accepts v. Any other leaves the task running with the rows noted, whose last is the turn's note.
func (s *Service) reviewTurnEnd(ctx context.Context, e env, noted decision, v domain.ResultVersion, r Report) (decision, error) {
	reason := "agent stopped after the first version: " + r.Text
	if r.Text == "" {
		review, err := s.inReviewTurn(ctx, noted.task.ID)
		if err != nil || !review {
			return noted, err
		}
		reason = domain.ReasonReviewedInSession
	}
	last := len(noted.rows) - 1
	d, err := e.accept(noted.task, v, reason, noted.rows[last])
	d.rows = append(noted.rows[:last:last], d.rows...)
	return d, err
}

// inReviewTurn tells whether the task's agent is in the review turn of its first version: the newest review prompt went
// in after the newest row that ended or restarted the task. The prompt goes in only between turns, so the first turn
// end after it is the review turn's.
func (s *Service) inReviewTurn(ctx context.Context, id domain.TaskID) (bool, error) {
	sent, found, err := s.store.NewestNote(ctx, id, domain.PhaseReview)
	if err != nil || !found {
		return false, wrapIf("look for the review note of "+string(id), err)
	}
	const page = 500
	for after := sent.Seq; ; {
		rows, err := s.store.EventsAfter(ctx, id, after, page)
		if err != nil {
			return false, fmt.Errorf("read the rows of %s after its review note: %w", id, err)
		}
		if slices.ContainsFunc(rows, endsWait) {
			return false, nil
		}
		if len(rows) < page {
			return true, nil
		}
		after = rows[len(rows)-1].Seq
	}
}

// endsWait tells whether r is a state row that ended or restarted the task. An ask's wait and its way back do not.
func endsWait(r domain.EventRow) bool {
	var d domain.StateData
	if r.Kind != domain.KindState || json.Unmarshal(r.Data, &d) != nil {
		return false
	}
	return slices.Contains([]string{domain.Done.String(), domain.Delivering.String(), domain.Failed.String(), domain.Cancelled.String(), domain.Queued.String()}, d.To)
}

// turnVersions loads the main versions of a task, and tells whether the task published a version of any output after its
// previous turn ended, or at all when no turn ended before, and the newest main version it published then, zero for none.
// The rows' order says what came after the turn's end, since a version and a note can carry the same time.
func (s *Service) turnVersions(ctx context.Context, id domain.TaskID) (main []domain.ResultVersion, fresh bool, published int, err error) {
	all, err := s.store.Versions(ctx, id)
	if err != nil {
		return nil, false, 0, fmt.Errorf("load versions of %s: %w", id, err)
	}
	prev, _, err := s.store.NewestNote(ctx, id, domain.PhaseTurn)
	if err != nil {
		return nil, false, 0, fmt.Errorf("look for the previous turn of %s: %w", id, err)
	}
	since, err := s.publishedAfter(ctx, id, prev.Seq)
	if err != nil {
		return nil, false, 0, err
	}
	main = domain.MainVersions(all)
	for _, v := range main {
		if since[v.N] {
			published = v.N
		}
	}
	return main, len(since) > 0, published, nil
}

// publishedAfter is the set of versions whose published row comes after row seq.
func (s *Service) publishedAfter(ctx context.Context, id domain.TaskID, seq int64) (map[int]bool, error) {
	const page = 200
	out := make(map[int]bool)
	for {
		rows, err := s.store.EventsAfter(ctx, id, seq, page)
		if err != nil {
			return nil, fmt.Errorf("read the rows of %s after %d: %w", id, seq, err)
		}
		for _, r := range rows {
			var d domain.PublishedData
			if r.Kind == domain.KindPublished && json.Unmarshal(r.Data, &d) == nil {
				out[d.Version] = true
			}
			seq = r.Seq
		}
		if len(rows) < page {
			return out, nil
		}
	}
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

// turnMove is what a turn end does to a running task that holds n main versions, and false when it leaves it running.
// A turn that published main version published, or only another output, which fresh says, ends with a reason that says so.
func turnMove(t domain.Task, n int, fresh bool, published int, r Report, idles bool) (op, bool) {
	switch {
	case n == 0 && r.Text != "":
		return op{signal: domain.SessionEnded, reason: "agent stopped: " + r.Text}, true
	case idles:
		return op{signal: domain.TurnEnded, reason: domain.ReasonIdle}, true
	case n == 0, t.ReviewPrompt != "" && n == 1:
		return op{}, false
	}
	if published > 0 {
		return op{signal: domain.TurnEnded, reason: domain.ReasonPublished(published)}, true
	}
	if fresh {
		return op{signal: domain.TurnEnded, reason: domain.ReasonAnsweredNewOutput}, true
	}
	return op{signal: domain.TurnEnded, reason: domain.ReasonAnsweredInSession}, true
}

// idles tells a running task that a clean turn's end leaves waiting for a message, as the rules of its flow say.
func (e env) idles(t domain.Task) bool {
	to, err := t.NextOn(e.flow(t), domain.TurnEnded)
	return err == nil && to == domain.Waiting
}

// accept moves a task that holds version v as if the publish that made it had been accepted, which delivers an answered
// task and ends a plain or event one, as its turn's end would. The row that says the agent stopped follows the move, so
// the delivery reads as one no publish will make.
func (e env) accept(t domain.Task, v domain.ResultVersion, reason string, stopped row) (decision, error) {
	signal := domain.Published
	if f := e.flow(t); f == domain.Plain || f == domain.Evented {
		signal = domain.TurnEnded
	}
	next, rows, err := e.move(t, signal, reason)
	if err != nil {
		return decision{}, err
	}
	return decision{task: next, rows: append(rows, stopped), effects: e.owed(next, v, v.N)}, nil
}

// noted records one runner note, once. The runner sends its notes again when its watch reopens, so a note the
// task already has is a repeat. A done task takes notes too, since its Box stops and starts while it is kept. A line that
// goes into a thread's task waiting for the turn a message began starts that wait again, as the turn begins only then.
func (s *Service) noted(ctx context.Context, e env, t domain.Task, r Report) (decision, error) {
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
	if phase, _ := domain.NotePhase(r.Text); phase == domain.PhaseLineOut && e.awaitsTurn(t) {
		t.IdleUntil = e.now.Add(domain.TurnBeginsWithin)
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
