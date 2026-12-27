package slack

import (
	"errors"
	"time"
)

// Sent is what Slack's answer to a call proves it did.
type Sent uint8

const (
	// Unknown is a call that was sent and got no answer that says what Slack did: a timeout, a server error or an answer
	// that does not read. It may have been done, so it is never made again.
	Unknown Sent = iota
	// Posted is a call Slack answered ok.
	Posted
	// NotPosted is a call Slack did not do: a refusal, an HTTP 429, no token, or a request that never left.
	NotPosted
)

// Outcome is what one answer from Slack proves: Posted with the message's timestamp, NotPosted with the Retry-After of an
// HTTP 429, or Unknown. Reason says a failure in a person's words. Replies and the cards of a thread read it alike.
type Outcome struct {
	Sent   Sent
	TS     string
	After  time.Duration
	Reason string
}

// OutcomeOf reads what a call proved: no error is Posted at ts, an error that shows Slack did nothing is NotPosted, and
// any other error Unknown.
func OutcomeOf(ts string, err error) Outcome {
	var e *callError
	switch {
	case err == nil:
		return Outcome{Sent: Posted, TS: ts}
	case errors.As(err, &e) && e.sure:
		return Outcome{Sent: NotPosted, After: e.after, Reason: e.reason()}
	}
	return Outcome{Sent: Unknown, Reason: ReplyUnconfirmed}
}
