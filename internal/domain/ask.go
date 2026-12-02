package domain

import "time"

// AskKind is what an Ask wants from the person.
type AskKind string

const (
	AskQuestion AskKind = "question"
	// AskPropose offers the team's home a change on a branch of its own. The agent never waits on it: a person
	// merges or drops the change on its page, also after the task ended.
	AskPropose AskKind = "propose"
)

// Ask is a question the task's agent put to a person. Key is the agent's tool call, so asking again returns the same
// Ask. Answered is false until a person answers; the agent's session goes on with Answer as the call's result.
// Superseded is an open ask whose session died: its agent was relaunched and takes no answer to it. A proposal's
// Branch is the home's branch that holds the change, and Change is the page a person merges or drops it on.
type Ask struct {
	ID             int64
	Task           TaskID
	Key            string
	Kind           AskKind
	Text           string
	Options        []string
	Created        time.Time
	Answered       bool
	Answer         string
	By             Person
	Superseded     bool
	Branch, Change string
}

// RevertAnswer and KeepAnswer settle a held-out revert: the portal's proposal, on the task whose home change lost on
// the held-out set, to merge the revert on Branch. It has no forge page, so a person answers it here.
const (
	RevertAnswer = "Revert"
	KeepAnswer   = "Keep the change"
)

// Revert tells whether the ask is a held-out revert. Every proposal of an agent has its forge page.
func (a Ask) Revert() bool { return a.Kind == AskPropose && a.Change == "" }

// Open tells whether the agent still waits for the ask's answer. It never waits on a proposal.
func (a Ask) Open() bool { return a.Kind != AskPropose && !a.Answered && !a.Superseded }

// ProposedFile is the new text of a file of the home, Path from its root, in a proposal.
type ProposedFile struct{ Path, Text string }
