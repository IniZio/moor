package main

import "github.com/IniZio/moor/internal/task"

// withOperations gives the task service the keep window and the time limit the operator set.
func withOperations(c task.Config, cfg config) task.Config {
	c.KeepWindow, c.TimeLimit, c.AskExpiry, c.StuckLimit = cfg.keepWindow, cfg.timeLimit, cfg.askExpiry, cfg.stuckLimit
	return c
}
