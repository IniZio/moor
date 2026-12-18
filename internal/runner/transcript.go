package runner

import (
	"context"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// DefaultTailEvery is how often the log of a working agent is read.
const DefaultTailEvery = 10 * time.Second

// toldKept is how many of the last rows a job keeps to tell again when a watch opens, since the portal keeps each once.
const toldKept = 500

// tailLog reads what the harness's log gained and tells it as a transcript line. A log that gained nothing, a harness
// with no reader and a read that failed tell nothing. It never changes the session's state.
func (r *Runner) tailLog(ctx context.Context, j *job, f wire.Fence) {
	r.mu.Lock()
	harness := j.harness
	r.mu.Unlock()
	j.tailing.Lock()
	defer j.tailing.Unlock()
	if j.tail == nil || j.tailed != harness {
		j.tail, j.tailed = r.cfg.Host.Transcript(f.Task, harness), harness
	}
	if j.tail == nil {
		return
	}
	rows, err := j.tail.Next(ctx)
	if err != nil {
		r.cfg.Log.Warn("read the session log", "task", f.Task, "err", err)
	}
	if len(rows) == 0 {
		return
	}
	items := make([]wire.TranscriptItem, len(rows))
	for i, row := range rows {
		items[i] = wire.TranscriptItem{Kind: string(row.Kind), Data: row.Data}
	}
	r.mu.Lock()
	j.told = append(j.told, items...)
	j.told = slices.Clone(j.told[max(0, len(j.told)-toldKept):])
	r.mu.Unlock()
	r.hub.emit(wire.TaskWatchLine{Fence: f, Part: wire.TranscriptPart, Transcript: &wire.Transcript{Items: items}})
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
