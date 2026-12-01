package main

import "github.com/IniZio/moor/internal/task"

// withOperations gives the task service the keep window and the time limit the operator set.
func withOperations(c task.Config, cfg config) task.Config {
	c.KeepWindow, c.TimeLimit, c.AskExpiry = cfg.keepWindow, cfg.timeLimit, cfg.askExpiry
	return c
}
