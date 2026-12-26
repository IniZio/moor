package domain

// StartRefusedError is a task refused the moment it is asked for, since its start would fail and waiting would not mend
// it. Reason is the sentence the person reads, with no secret in it. Case names the case of a Try with several, which
// the refusal stopped whole, and is empty for any other start.
type StartRefusedError struct{ Reason, Case string }

func (e *StartRefusedError) Error() string {
	if e.Case == "" {
		return e.Reason
	}
	return "case " + e.Case + ": " + e.Reason
}

// Is makes the refusal a domain.ErrRefused, which the tools of a task that starts a task word as a refusal.
func (e *StartRefusedError) Is(target error) bool { return target == ErrRefused }
