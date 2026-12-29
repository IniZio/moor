package wire

import "time"

// Revived is when a runner started a launch's session again on a revive, by its own clock, and how it started it.
type Revived struct {
	At      time.Time `json:"at"`
	Summary bool      `json:"summary,omitempty"`
}
