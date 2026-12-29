package wire

import "time"

// Revived is when a runner started a launch's session again on a revive, by its own clock, and how it started it.
type Revived struct {
	At      time.Time `json:"at"`
	Summary bool      `json:"summary,omitempty"`
}

// ListedPart is a part of a listed task, such as box or box-web: its container's state, last exit and newest revive.
type ListedPart struct {
	Name       string    `json:"name"`
	State      string    `json:"state"`
	ExitCode   int       `json:"exit_code"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	RevivedAt  time.Time `json:"revived_at,omitzero"`
}

// PartMissing is the state of a part the host has no container for.
const PartMissing = "missing"
