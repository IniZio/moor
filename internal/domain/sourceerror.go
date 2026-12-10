package domain

import (
	"errors"
	"time"
)

// SourceError is a call to an event's source that failed. Reason says how in a person's words, such as "GitHub
// answered 503". Down says the source took no call just then, so the same one may work later, no sooner than After.
type SourceError struct {
	Reason string
	Down   bool
	After  time.Duration
	Err    error
}

func (e *SourceError) Error() string { return e.Err.Error() }
func (e *SourceError) Unwrap() error { return e.Err }

// SourceReason is the plain reason of err when a source gave one, and else its whole text.
func SourceReason(err error) string {
	if e, ok := errors.AsType[*SourceError](err); ok {
		return e.Reason
	}
	return err.Error()
}
