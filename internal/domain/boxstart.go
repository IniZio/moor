package domain

// BoxStart is what a start of a Box did on its host: it ran already, it was stopped and now runs with new processes, or
// it was asleep and runs as it was.
type BoxStart uint8

const (
	BoxWasRunning BoxStart = iota
	BoxStartedFromStop
	BoxWokeFromSleep
)
