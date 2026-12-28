package runner

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// DefaultTailEvery is how often the log of a working agent is read.
const DefaultTailEvery = 10 * time.Second

// DefaultTurnSettle is how long the end of a turn waits for the log to tell the agent's last message, which the harness
// can write after it ends the turn.
const DefaultTurnSettle = 2 * time.Second

// toldKept is how many of the last rows a job keeps to tell again when a watch opens, since the portal keeps each once.
const toldKept = 500

// tailLog reads what the harness's log gained and tells it as a transcript line. A log that gained nothing, a harness
// with no reader and a read that failed tell nothing, and a harness with no reader is logged once. It never changes the
// session's state. It says whether the log can stand as read: there is no reader, or the last row it gained is the
// agent's own message.
func (r *Runner) tailLog(ctx context.Context, j *job, f wire.Fence) bool {
	r.mu.Lock()
	harness := j.harness
	r.mu.Unlock()
	j.tailing.Lock()
	defer j.tailing.Unlock()
	if !j.asked || j.tailed != harness {
		j.tail, j.tailed, j.asked = r.cfg.Host.Transcript(f.Task, harness), harness, true
		if j.tail == nil {
			r.cfg.Log.Warn("no reader for the agent's log: its rows and last message are not told", "task", f.Task, "harness", harness)
		}
	}
	if j.tail == nil {
		return true
	}
	rows, err := j.tail.Next(ctx)
	if err != nil {
		r.cfg.Log.Warn("read the session log", "task", f.Task, "err", err)
	}
	if len(rows) == 0 {
		return false
	}
	r.mu.Lock()
	markTyped(j, rows)
	r.mu.Unlock()
	items := make([]wire.TranscriptItem, len(rows))
	for i, row := range rows {
		items[i] = wire.TranscriptItem{Kind: string(row.Kind), Data: row.Data}
	}
	r.mu.Lock()
	j.told = append(j.told, items...)
	j.told = slices.Clone(j.told[max(0, len(j.told)-toldKept):])
	r.mu.Unlock()
	r.hub.emit(wire.TaskWatchLine{Fence: f, Part: wire.TranscriptPart, Transcript: &wire.Transcript{Items: items}})
	return endsOnAgentMessage(rows)
}

func endsOnAgentMessage(rows []domain.TranscriptRow) bool {
	last := rows[len(rows)-1]
	var m domain.MessageData
	return last.Kind == domain.KindMessage && json.Unmarshal(last.Data, &m) == nil && m.Role == domain.RoleAgent
}

// tailTurnEnd reads the log at the end of a turn. When it does not end on the agent's message it waits a moment and reads
// once more, so the turn's last message is told before the turn is.
func (r *Runner) tailTurnEnd(ctx context.Context, j *job, f wire.Fence) {
	if r.tailLog(ctx, j, f) {
		return
	}
	wait := r.cfg.TurnSettle
	if wait == 0 {
		wait = DefaultTurnSettle
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(wait):
	}
	r.tailLog(ctx, j, f)
}

// tailWhileWorking reads the log every cfg.TailEvery while the session shows an agent on a turn, so the rows of its tool
// calls appear as they happen. The end of a turn reads it once more.
func (r *Runner) tailWhileWorking(ctx context.Context, j *job, f wire.Fence) {
	every := r.cfg.TailEvery
	if every <= 0 {
		every = DefaultTailEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		r.mu.Lock()
		working := j.session != nil && j.session.State == wire.SessionWorking
		r.mu.Unlock()
		if working {
			r.tailLog(ctx, j, f)
		}
	}
}

// toldLevel is the rows last told as one line, for a watch that opens, or nothing when none were.
func toldLevel(j *job, f wire.Fence) []wire.TaskWatchLine {
	if len(j.told) == 0 {
		return nil
	}
	return []wire.TaskWatchLine{{Fence: f, Part: wire.TranscriptPart, Transcript: &wire.Transcript{Items: slices.Clone(j.told)}}}
}
