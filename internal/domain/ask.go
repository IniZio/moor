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
	// Spec is set on a proposal of the task's repository spec, which a person applies or drops here.
	Spec *SpecChange
	// Expires is when an unanswered ask ends unanswered, and is zero when nothing ends it.
	Expires time.Time
}

// SpecChange is the whole new text of the task's repository spec an agent proposes, over version Base. A person
// applies it as version Base+1 or drops it; once the spec moved on past Base, Apply leaves it stale.
type SpecChange struct {
	Base int
	Text string
}

// ApplyAnswer and DropAnswer settle a repository spec proposal. StaleAnswer is what Apply leaves when the spec moved
// on past the proposal's base: nothing saved.
const (
	ApplyAnswer = "Apply"
	DropAnswer  = "Drop"
	StaleAnswer = "Stale"
)

// RevertAnswer and KeepAnswer settle a held-out revert: the portal's proposal, on the task whose home change lost on
// the held-out set, to merge the revert on Branch. It has no forge page, so a person answers it here.
const (
	RevertAnswer = "Revert"
	KeepAnswer   = "Keep the change"
)

// Revert tells whether the ask is a held-out revert. Every proposal of an agent has its forge page.
func (a Ask) Revert() bool { return a.Kind == AskPropose && a.Change == "" && a.Spec == nil }

// Expired tells whether the ask ended unanswered by now.
func (a Ask) Expired(now time.Time) bool {
	return !a.Answered && !a.Expires.IsZero() && !now.Before(a.Expires)
}

// Open tells whether the agent still waits for the ask's answer. It never waits on a proposal.
func (a Ask) Open() bool { return a.Kind != AskPropose && !a.Answered && !a.Superseded }

// ProposedFile is the new text of a file of the home, Path from its root, in a proposal.
type ProposedFile struct{ Path, Text string }
