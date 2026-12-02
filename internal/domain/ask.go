package domain

import "time"

// AskKind is what an Ask wants from the person.
type AskKind string

const AskQuestion AskKind = "question"

// Ask is a question the task's agent put to a person. Key is the agent's tool call, so asking again returns the same
// Ask. Answered is false until a person answers; the agent's session goes on with Answer as the call's result.
// Superseded is an open ask whose session died: its agent was relaunched and takes no answer to it.
type Ask struct {
	ID         int64
	Task       TaskID
	Key        string
	Kind       AskKind
	Text       string
	Options    []string
	Created    time.Time
	Answered   bool
	Answer     string
	By         Person
	Superseded bool
}

// Open tells whether the ask still waits for an answer.
func (a Ask) Open() bool { return !a.Answered && !a.Superseded }
