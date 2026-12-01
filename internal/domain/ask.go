package domain

import "time"

// AskKind is what an Ask wants from the person.
type AskKind string

const AskQuestion AskKind = "question"

// Ask is a question the task's agent put to a person. Key is the agent's tool call, so asking again returns the same
// Ask. Answered is false until a person answers; the agent's session goes on with Answer as the call's result.
type Ask struct {
	ID       int64
	Task     TaskID
	Key      string
	Kind     AskKind
	Text     string
	Options  []string
	Created  time.Time
	Answered bool
	Answer   string
	By       Person
}
