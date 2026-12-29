package runner

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// execTold is how far the runner told an exec that outlived its call: running, then one end. Every exec moves by on,
// and a line goes out when the word the wire gives its state changes, so an exec is told running once and its end once,
// whether a wait, a kill or its Box's watcher saw the end first.
type execTold int

const (
	toldRunning execTold = iota
	// toldStopping is a running exec a kill signalled: the end it comes to is told killed. The wire still says running.
	toldStopping
	toldEnded
	toldKilled
	toldGone
)

// execSeen is what the runner learned of an exec.
type execSeen int

const (
	seenKill execSeen = iota
	seenEnded
	seenGone
)

var toldWords = [...]string{toldRunning: wire.ExecRunning, toldStopping: wire.ExecRunning, toldEnded: wire.ExecEnded, toldKilled: wire.ExecKilled, toldGone: wire.ExecGone}

func (s execTold) over() bool { return s >= toldEnded }

func (s execTold) on(e execSeen) execTold {
	switch {
	case s.over():
		return s
	case e == seenKill:
		return toldStopping
	case e == seenEnded && s == toldStopping:
		return toldKilled
	case e == seenEnded:
		return toldEnded
	}
	return toldGone
}

// watchedExec is an exec of the launch Fence that outlived its call, as the runner last told it. Every one stays, its
// end too, until the task is removed, and is a level of every watch that opens: a link can drop after the write of an
// end, and the portal keeps one end per exec. So a task holds one of these small records per command that outlived
// its call, for its life, and HeldDir keeps them, so a restart tells an end it missed.
type watchedExec struct {
	Fence wire.Fence     `json:"fence"`
	Box   domain.BoxName `json:"box"`
	N     int            `json:"n"`
	Told  execTold       `json:"told"`
	Code  int            `json:"code,omitempty"`
}

func (w *watchedExec) exec() domain.Exec { return domain.Exec{Box: w.Box, N: w.N} }

func (w *watchedExec) line() wire.TaskWatchLine {
	return wire.TaskWatchLine{Fence: w.Fence, Part: wire.ExecPart, State: toldWords[w.Told], Code: w.Code, Exec: &wire.WatchExec{Box: string(w.Box), N: w.N}}
}

// lookedAt tells what a wait, a kill or a watcher found of exec e. One that still runs once its call answers outlived
// the call, and is watched from then on, from toldStopping when a kill answers it; an end is told only of an exec
// watched.
func (r *Runner) lookedAt(f wire.Fence, e domain.Exec, look ExecLook, from execTold) {
	switch look.State {
	case domain.ExecRunning:
		r.armExec(f, e, from)
	case domain.ExecEnded:
		r.tellExec(f.Task, e, seenEnded, look.Code)
	case domain.ExecGone, domain.ExecUnknown:
		r.tellExec(f.Task, e, seenGone, 0)
	}
}

// armExec tells exec e running and watches its Box, unless the runner watches it already.
func (r *Runner) armExec(f wire.Fence, e domain.Exec, from execTold) {
	r.recordExec(&watchedExec{Fence: f, Box: e.Box, N: e.N, Told: from})
}

// recordExec keeps w, tells it, and watches its Box while it runs, unless the runner keeps that exec already.
func (r *Runner) recordExec(w *watchedExec) {
	j := r.job(w.Fence.Task)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := j.execs[w.exec()]; ok {
		return
	}
	if j.execs == nil {
		j.execs = map[domain.Exec]*watchedExec{}
	}
	j.execs[w.exec()] = w
	r.saveExecs(j)
	r.hub.emit(w.line())
	if !w.Told.over() {
		r.watchBoxLocked(j, w.Box)
	}
}

// watchBoxLocked starts the watcher of the task's Box box under mu, unless one runs.
func (r *Runner) watchBoxLocked(j *job, box domain.BoxName) {
	if j.boxWatch[box] {
		return
	}
	if j.boxWatch == nil {
		j.boxWatch = map[domain.BoxName]bool{}
	}
	j.boxWatch[box] = true
	r.wg.Go(func() { r.watchBox(j.task, box) })
}

// tellExec moves a watched exec by what was seen, and tells it when its word changed. It is under mu, so of a wait, a
// kill and the watcher, the first to see the end tells it.
func (r *Runner) tellExec(task string, e domain.Exec, seen execSeen, code int) {
	j := r.job(task)
	r.mu.Lock()
	defer r.mu.Unlock()
	w := j.execs[e]
	if w == nil {
		return
	}
	next := w.Told.on(seen)
	if next == w.Told {
		return
	}
	word := toldWords[w.Told]
	w.Told = next
	if next == toldEnded || next == toldKilled {
		w.Code = code
	}
	r.saveExecs(j)
	if toldWords[next] != word {
		r.hub.emit(w.line())
	}
}

// watchBox looks once a second at every exec the runner watches in the task's Box, all in one look, until none there
// runs: each ended, or was told gone as its Box stopped or its task was removed.
func (r *Runner) watchBox(task string, box domain.BoxName) {
	for {
		ws := r.runningIn(task, box)
		if len(ws) == 0 {
			return
		}
		r.lookAtBox(task, box, ws)
		select {
		case <-time.After(execPoll):
		case <-r.ctx.Done():
			return
		}
	}
}

// runningIn gives the watched execs of the task's Box that did not end, and once none is left ends its watch, under
// mu so an exec armed after it is watched again.
func (r *Runner) runningIn(task string, box domain.BoxName) []watchedExec {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[task]
	if j == nil {
		return nil
	}
	var out []watchedExec
	for _, w := range j.execs {
		if w.Box == box && !w.Told.over() {
			out = append(out, *w)
		}
	}
	if len(out) == 0 {
		delete(j.boxWatch, box)
	}
	return out
}

// lookAtBox looks at ws, the execs of the Box not told ended, in one look, so an end already kept is read no more,
// and tells each of them that no longer runs. A look that fails is gone for all of them when the Box no longer runs,
// and is tried again otherwise; an exec the look left out is looked at alone.
func (r *Runner) lookAtBox(task string, box domain.BoxName, ws []watchedExec) {
	looks, err := r.cfg.Host.LookExecs(r.ctx, task, box, numbersOf(ws)...)
	switch {
	case r.ctx.Err() != nil:
		return
	case err != nil:
		r.lookFailed(task, box, ws, err)
		return
	}
	for _, w := range ws {
		look, ok := looks[w.N]
		if !ok {
			look, ok = r.lookAlone(task, w)
		}
		if ok && look.State != domain.ExecRunning {
			r.lookedAt(w.Fence, w.exec(), look, w.Told)
		}
	}
}

func numbersOf(ws []watchedExec) []int {
	ns := make([]int, len(ws))
	for i, w := range ws {
		ns[i] = w.N
	}
	return ns
}

// lookAlone looks at one watched exec: one with no command file is gone, and a look that fails is tried again.
func (r *Runner) lookAlone(task string, w watchedExec) (ExecLook, bool) {
	look, err := r.awaitExec(task, w.exec(), 0)
	var refused *wire.Error
	switch {
	case errors.As(err, &refused):
		return ExecLook{State: domain.ExecGone}, true
	case err != nil:
		r.cfg.Log.Warn("look at a watched exec", "task", task, "box", w.Box, "exec", w.N, "err", err)
		return look, false
	}
	return look, true
}

// lookFailed tells ws gone when the Box no longer runs, and leaves them be when it sleeps: a paused Box's execs cannot be
// looked at, and are not gone.
func (r *Runner) lookFailed(task string, box domain.BoxName, ws []watchedExec, err error) {
	if h, found, herr := r.held(r.ctx, task); herr == nil && found && boxState(h, box) == paused {
		return
	}
	if !r.boxRuns(task, box) {
		for _, w := range ws {
			r.tellExec(task, w.exec(), seenGone, 0)
		}
		return
	}
	r.cfg.Log.Warn("look at the watched execs", "task", task, "box", box, "err", err)
}

// boxRuns is false only when the host shows the task's Box not running: a list that fails says nothing.
func (r *Runner) boxRuns(task string, box domain.BoxName) bool {
	h, found, err := r.held(r.ctx, task)
	return err != nil || found && boxState(h, box) == running
}

// execLevels are the lines of the task's watched execs, their ends too, by Box and number.
func (r *Runner) execLevels(task string) []wire.TaskWatchLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[task]
	if j == nil {
		return nil
	}
	ws := slices.SortedFunc(maps.Values(j.execs), func(a, b *watchedExec) int { return cmp.Or(cmp.Compare(a.Box, b.Box), cmp.Compare(a.N, b.N)) })
	out := make([]wire.TaskWatchLine, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.line())
	}
	return out
}

// goneExecs tells gone every watched exec of the task in a Box of boxes, or in any Box with none named, as its Box
// stops or goes. The Box's watcher ends at its next look, as none there runs.
func (r *Runner) goneExecs(task string, boxes ...domain.BoxName) {
	j := r.job(task)
	r.mu.Lock()
	var gone []domain.Exec
	for e := range j.execs {
		if len(boxes) == 0 || slices.Contains(boxes, e.Box) {
			gone = append(gone, e)
		}
	}
	r.mu.Unlock()
	for _, e := range gone {
		r.tellExec(task, e, seenGone, 0)
	}
}

// forgetExecs drops what the runner keeps of a task it removes.
func (r *Runner) forgetExecs(j *job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j.execs = nil
	r.saveExecs(j)
}

// adoptExecs takes back the watched execs a runner before this process kept for the launch h, watches their Boxes, and
// looks at every running Box of it in one look each: a command running there with no record is watched, as a call
// that waited for it was cut. When what was kept could not be read, an exec the look shows ended or gone that has no
// record is told so once, as it may have been told running.
func (r *Runner) adoptExecs(h Held) {
	kept, lost := r.takeBackExecs(h.Fence)
	if lost {
		r.cfg.Log.Warn("read the watched execs: telling the ends the share shows", "task", h.Fence.Task)
	}
	j := r.job(h.Fence.Task)
	r.mu.Lock()
	for _, w := range kept {
		if !w.Told.over() {
			r.watchBoxLocked(j, w.Box)
		}
	}
	r.mu.Unlock()
	for _, box := range boxesOf(h, "") {
		if boxState(h, box) == running {
			r.rescanBox(h.Fence, box, lost)
		}
	}
}

func (r *Runner) rescanBox(f wire.Fence, box domain.BoxName, lost bool) {
	looks, err := r.cfg.Host.LookExecs(r.ctx, f.Task, box)
	if err != nil {
		r.cfg.Log.Warn("look at the execs", "task", f.Task, "box", box, "err", err)
		return
	}
	for _, n := range slices.Sorted(maps.Keys(looks)) {
		w := &watchedExec{Fence: f, Box: box, N: n}
		switch look := looks[n]; {
		case look.State == domain.ExecRunning:
		case !lost:
			continue
		case look.State == domain.ExecEnded:
			w.Told, w.Code = toldEnded, look.Code
		default:
			w.Told = toldGone
		}
		r.recordExec(w)
	}
}
