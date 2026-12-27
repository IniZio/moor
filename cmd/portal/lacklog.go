package main

import (
	"log/slog"
	"strings"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// lackLog says in the service log which optional permissions the GitHub App's installation on an owner lacks. An
// installation changes only when an owner approves a permission, so it says it once for each owner and set of areas
// until the process restarts, and not for each task or token.
type lackLog struct {
	log  *slog.Logger
	mu   sync.Mutex
	told map[string]bool
}

func newLackLog(log *slog.Logger) *lackLog { return &lackLog{log: log, told: map[string]bool{}} }

// say logs what a minted token went without, once. It names the owner and the areas, never the token.
func (l *lackLog) say(lack domain.Lack) {
	if lack.None() {
		return
	}
	owner, _, _ := strings.Cut(string(lack.Repo.Path), "/")
	areas := make([]string, len(lack.Areas))
	for i, k := range lack.Areas {
		areas[i] = k.Title()
	}
	key := owner + "|" + strings.Join(areas, ",")
	l.mu.Lock()
	again := l.told[key]
	l.told[key] = true
	l.mu.Unlock()
	if !again {
		l.log.Info("github app lacks optional permissions", "owner", owner, "areas", strings.Join(areas, ", "))
	}
}
