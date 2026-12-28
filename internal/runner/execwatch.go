package runner

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// execTold is how far the runner told an exec that outlived its call: running, then one end. Every exec moves by on,
// and a line goes out when the word the wire gives its state changes, so an exec is told running once and its end once,
// whether a wait, a kill or its watcher saw the end first.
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

// watchedExec is an exec of the launch Fence that outlived its call, as the runner last told it. One that ended stays
// until a watch sent its end or the task is removed, and HeldDir keeps them all, so a restart tells an end it missed.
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

// lookedAt tells what a wait or a kill found of exec e. One that still runs once its call answers outlived the call,
// and is watched from then on; an end is told only of an exec watched.
func (r *Runner) lookedAt(f wire.Fence, e domain.Exec, look ExecLook) {
	switch look.State {
	case domain.ExecRunning:
		r.armExec(f, e)
	case domain.ExecEnded:
		r.tellExec(f.Task, e, seenEnded, look.Code)
	case domain.ExecGone, domain.ExecUnknown:
		r.tellExec(f.Task, e, seenGone, 0)
	}
}

// armExec tells exec e running and starts its watcher, unless the runner watches it already.
func (r *Runner) armExec(f wire.Fence, e domain.Exec) {
	j := r.job(f.Task)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := j.execs[e]; ok {
		return
	}
	if j.execs == nil {
		j.execs = map[domain.Exec]*watchedExec{}
	}
	w := &watchedExec{Fence: f, Box: e.Box, N: e.N}
	j.execs[e] = w
	r.saveExecs(j)
	r.hub.emit(w.line())
	r.wg.Go(func() { r.watchExec(f, e) })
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

// watchExec looks at exec e once a second until it ends or the runner stops watching it, as a wait or a kill told its
// end or its task was removed. A look that fails is gone when the exec's Box no longer runs, and is tried again otherwise.
func (r *Runner) watchExec(f wire.Fence, e domain.Exec) {
	for r.watching(f.Task, e) {
		look, err := r.awaitExec(f.Task, e, 0)
		var refused *wire.Error
		switch {
		case r.ctx.Err() != nil:
			return
		case err == nil && look.State != domain.ExecRunning:
			r.lookedAt(f, e, look)
			return
		case err == nil:
		case errors.As(err, &refused), !r.boxRuns(f.Task, e.Box):
			r.tellExec(f.Task, e, seenGone, 0)
			return
		default:
			r.cfg.Log.Warn("look at a watched exec", "task", f.Task, "box", e.Box, "exec", e.N, "err", err)
		}
		select {
		case <-time.After(execPoll):
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *Runner) watching(task string, e domain.Exec) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[task]
	if j == nil {
		return false
	}
	w := j.execs[e]
	return w != nil && !w.Told.over()
}

// boxRuns is false only when the host shows the task's Box not running: a list that fails says nothing.
func (r *Runner) boxRuns(task string, box domain.BoxName) bool {
	h, found, err := r.held(r.ctx, task)
	return err != nil || found && boxState(h, box) == running
}

// execLevels are the lines of the task's watched execs, by Box and number.
func (r *Runner) execLevels(task string) []wire.TaskWatchLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[task]
	if j == nil {
		return nil
	}
	ws := slices.SortedFunc(func(yield func(*watchedExec) bool) {
		for _, w := range j.execs {
			if !yield(w) {
				return
			}
		}
	}, func(a, b *watchedExec) int { return cmp.Or(cmp.Compare(a.Box, b.Box), cmp.Compare(a.N, b.N)) })
	out := make([]wire.TaskWatchLine, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.line())
	}
	return out
}

// execSent forgets an exec whose end a watch sent: the portal has it.
func (r *Runner) execSent(l wire.TaskWatchLine) {
	if l.Part != wire.ExecPart || l.Exec == nil || l.State == wire.ExecRunning {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[l.Task]
	if j == nil {
		return
	}
	e := domain.Exec{Box: domain.BoxName(l.Exec.Box), N: l.Exec.N}
	if w := j.execs[e]; w != nil && w.Told.over() {
		delete(j.execs, e)
		r.saveExecs(j)
	}
}

// goneExecs tells gone every watched exec of the task in a Box of boxes, or in any Box with none named, as its Box
// stops or goes.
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

// adoptExecs takes back the watched execs a runner before this process kept for the launch h, and watches every
// command still running in a running Box of it: a call that waited for one was cut. An exec kept that ended while no
// runner watched is told ended by its watcher's first look.
func (r *Runner) adoptExecs(h Held) {
	for _, w := range r.takeBackExecs(h.Fence) {
		if !w.Told.over() {
			r.wg.Go(func() { r.watchExec(w.Fence, w.exec()) })
		}
	}
	for _, box := range boxesOf(h, "") {
		if boxState(h, box) != running {
			continue
		}
		ns, err := r.cfg.Host.RunningExecs(r.ctx, h.Fence.Task, box)
		if err != nil {
			r.cfg.Log.Warn("find the running execs", "task", h.Fence.Task, "box", box, "err", err)
		}
		for _, n := range ns {
			r.armExec(h.Fence, domain.Exec{Box: box, N: n})
		}
	}
}

// takeBackExecs gives the watched execs HeldDir kept for the launch f, once a process, and watches them again.
func (r *Runner) takeBackExecs(f wire.Fence) []watchedExec {
	j := r.job(f.Task)
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.execs != nil {
		return nil
	}
	kept := r.loadExecs(f)
	j.execs = map[domain.Exec]*watchedExec{}
	for _, w := range kept {
		j.execs[w.exec()] = &w
	}
	return kept
}

func (r *Runner) execsPath(task string) string {
	if r.cfg.HeldDir == "" {
		return ""
	}
	return filepath.Join(r.cfg.HeldDir, url.PathEscape(task)+".execs.json")
}

// saveExecs writes the job's watched execs under mu, or removes the file once none is left.
func (r *Runner) saveExecs(j *job) {
	path := r.execsPath(j.task)
	if path == "" {
		return
	}
	if len(j.execs) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.cfg.Log.Warn("remove the watched execs", "task", j.task, "err", err)
		}
		return
	}
	ws := make([]watchedExec, 0, len(j.execs))
	for _, w := range j.execs {
		ws = append(ws, *w)
	}
	b, err := json.Marshal(ws)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = os.WriteFile(path+".new", b, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".new", path)
	}
	if err != nil {
		r.cfg.Log.Warn("keep the watched execs", "task", j.task, "err", err)
	}
}

// loadExecs reads the watched execs kept for the launch f; those of another launch went with its Boxes.
func (r *Runner) loadExecs(f wire.Fence) []watchedExec {
	path := r.execsPath(f.Task)
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	var ws []watchedExec
	if err != nil || json.Unmarshal(b, &ws) != nil {
		return nil
	}
	return slices.DeleteFunc(ws, func(w watchedExec) bool { return w.Fence.Run != f.Run })
}
