package domain

import "time"

// BoxCommand is exec N of a held Box as its page tells it: who ran it, what, and how it stands.
type BoxCommand struct {
	N int
	// By is the person whose agent ran it, and Client that agent's own name for itself, empty when it told none. Task is
	// the task whose agent ran it instead, which has neither.
	By     Person
	Client string
	Task   TaskID
	// Command may hold a secret, so only whoever may enter the Box reads it, and no log line names it.
	Command            string
	StartedAt, EndedAt time.Time
	Phase              CommandPhase
	Code               int
}

// BoxExec names exec N of the held Box Key.
type BoxExec struct {
	Key TaskID
	N   int
}

// KeptBoxCommands is how many of a Box's newest commands are kept, beside every one that still runs.
const KeptBoxCommands = 50
