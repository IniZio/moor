package domain

import (
	"fmt"
	"time"
)

// ResultVersion is one published result page of a task. Digest is unique within a task. WithdrawnBy is the later
// version that took this one back, zero while it stands; a withdrawn version keeps its row and loses its page.
type ResultVersion struct {
	Task           TaskID
	N              int
	EntryURL       string
	Line           string
	Summary        string
	Digest         string
	PublishedAt    time.Time
	WithdrawnAt    time.Time
	WithdrawnBy    int
	WithdrawReason string
}

// Withdrawal is an earlier version a publish takes back, and the one line that says why.
type Withdrawal struct {
	Version int    `json:"version"`
	Reason  string `json:"reason"`
}

// WithdrawnError is a read of the page of a version a later one withdrew.
type WithdrawnError struct {
	Version, By int
	Reason      string
}

func (e *WithdrawnError) Error() string {
	return fmt.Sprintf("version %d was withdrawn by version %d: %s", e.Version, e.By, e.Reason)
}
