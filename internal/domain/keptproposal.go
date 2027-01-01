package domain

import "time"

// KeptAnswer is the answer to a proposal of a task a Try measures. It is final: no person decides such a proposal.
const KeptAnswer = "The Try kept this proposal. No one decides it during a Try, so go on as if it were dropped."

// KeptProposal is a proposal that a task a Try measures made. The Try keeps it apart from the asks that people get, so
// no Inbox lists it and no message tells of it. Key is the agent's tool call, so a repeated call keeps one.
//
// A change of the organisation's home holds its Files, each over the path it gives. A proposal of a saved task or of the
// repository's settings holds Spec: the whole proposed text, and in Base the version it changes. Spec.File is empty for
// the repository's settings, as on an Ask.
type KeptProposal struct {
	ID      int64
	Task    TaskID
	Key     string
	Text    string
	Files   []ProposedFile
	Spec    *SpecChange
	Created time.Time
}

// Answer is what the agent's call gets back for the proposal: an ask that is answered already and that no store holds,
// so it has no ID.
func (p KeptProposal) Answer() Ask {
	return Ask{Task: p.Task, Key: p.Key, Kind: AskPropose, Text: p.Text, Created: p.Created, Answered: true, Answer: KeptAnswer}
}

// KeptByTry tells whether the ask is the answer to a proposal that a Try kept, which holds no change and no spec.
func (a Ask) KeptByTry() bool { return a.ID == 0 && a.Answered && a.Answer == KeptAnswer }

// SavedByAgent tells whether the ask is the answer to a proposal that gave no more access, applied with no person.
func (a Ask) SavedByAgent() bool {
	return a.ID == 0 && a.Answered && a.Answer == ApplyAnswer && a.Spec != nil
}
