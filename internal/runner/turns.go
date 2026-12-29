package runner

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"github.com/IniZio/moor/internal/wire"
)

// turnCount is what the runner adds to a launch's session count of turns: the turn ends it told that the session
// counted no turn for, as Claude Code's turns that left shells running. Each such end is a turn of its own, and so is
// the one the session counts once the agent leaves working, so no two ends share a number. Background says the last
// state told was such an end, so one end is counted once. HeldDir keeps it, so a runner restart in the middle numbers
// on. Seen is the session's own count last told: a count below it is a session of a desk that started again, which
// counts from nothing, so its turns number on after Seen.
type turnCount struct {
	Run        int64 `json:"run"`
	Extra      int64 `json:"extra"`
	Background bool  `json:"background,omitempty"`
	Seen       int64 `json:"seen,omitempty"`
}

// numberTurn gives s the turn number the task is told: the session's count and the ends in the background before it,
// and this one when s is one.
func (r *Runner) numberTurn(j *job, f wire.Fence, s SessionState) SessionState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.turns == nil || j.turns.Run != f.Run {
		j.turns = r.loadTurns(f)
	}
	c := *j.turns
	if s.State != wire.SessionFinished {
		if s.Turn < c.Seen {
			c.Extra, c.Background = c.Extra+c.Seen, false
		}
		c.Seen = s.Turn
	}
	if s.Background && !c.Background {
		c.Extra++
	}
	c.Background = s.Background
	if c != *j.turns {
		*j.turns = c
		r.saveTurns(f.Task, c)
	}
	if s.Turn > 0 || s.Background || c.Extra > 0 {
		s.Turn += c.Extra
	}
	return s
}

func (r *Runner) turnsPath(task string) string {
	if r.cfg.HeldDir == "" {
		return ""
	}
	return filepath.Join(r.cfg.HeldDir, url.PathEscape(task)+".turns.json")
}

// loadTurns reads the count kept for the launch f, or starts one at nothing for a launch it has none for.
func (r *Runner) loadTurns(f wire.Fence) *turnCount {
	c := turnCount{Run: f.Run}
	path := r.turnsPath(f.Task)
	if path == "" {
		return &c
	}
	b, err := os.ReadFile(path)
	var kept turnCount
	if err == nil && json.Unmarshal(b, &kept) == nil && kept.Run == f.Run {
		c = kept
	}
	return &c
}

func (r *Runner) saveTurns(task string, c turnCount) {
	path := r.turnsPath(task)
	if path == "" {
		return
	}
	b, err := json.Marshal(c)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = os.WriteFile(path, b, 0o600)
	}
	if err != nil {
		r.cfg.Log.Warn("keep the turn count", "task", task, "err", err)
	}
}

// forgetTurns removes the count kept for a task the runner removes.
func (r *Runner) forgetTurns(j *job, task string) {
	r.mu.Lock()
	j.turns = nil
	r.mu.Unlock()
	if path := r.turnsPath(task); path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.cfg.Log.Warn("remove the turn count", "task", task, "err", err)
		}
	}
}
