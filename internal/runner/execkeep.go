package runner

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// takeBackExecs gives the watched execs HeldDir kept for the launch f, once a process, and keeps them again. Lost is
// true when HeldDir kept a file it could not read.
func (r *Runner) takeBackExecs(f wire.Fence) (kept []watchedExec, lost bool) {
	j := r.job(f.Task)
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.execs != nil {
		return nil, false
	}
	kept, lost = r.loadExecs(f)
	j.execs = map[domain.Exec]*watchedExec{}
	for i := range kept {
		j.execs[kept[i].exec()] = &kept[i]
	}
	return kept, lost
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

// loadExecs reads the watched execs kept for the launch f; those of another launch went with its Boxes. Lost is true
// for a file that is there and does not read.
func (r *Runner) loadExecs(f wire.Fence) (kept []watchedExec, lost bool) {
	path := r.execsPath(f.Task)
	if path == "" {
		return nil, false
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	var ws []watchedExec
	if err != nil || json.Unmarshal(b, &ws) != nil {
		return nil, true
	}
	return slices.DeleteFunc(ws, func(w watchedExec) bool { return w.Fence.Run != f.Run }), false
}
