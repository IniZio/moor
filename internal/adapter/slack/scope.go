package slack

import (
	"errors"
	"strings"
)

// scopeWords says in a person's words that the Slack app lacks the scope Slack named in a missing_scope answer, and what
// fixes it. Slack names the scopes the call takes, any one of which does, and the words name them all.
func scopeWords(needed string) string {
	const fix = "reinstall the Slack app"
	switch scopes := strings.Split(needed, ","); {
	case needed == "":
		return "the Slack app lacks a scope it needs, so someone must add it and " + fix
	case len(scopes) == 1:
		return "the Slack app lacks the " + needed + " scope, so someone must add it and " + fix
	default:
		return "the Slack app lacks one of these scopes: " + strings.Join(scopes, ", ") + ", so someone must add one of them and " + fix
	}
}

// lookupFailed is a failed lookup of Slack's, with the reason a person reads when Slack said the app lacks a scope.
func lookupFailed(err error) error {
	if needed, ok := ScopeNeeded(err); ok {
		return failed(scopeWords(needed), err)
	}
	return err
}

// ScopeNeeded is the scopes, comma separated, that Slack named when it refused a call for want of a scope of the app,
// any one of which the call takes. ok is false for any other error.
func ScopeNeeded(err error) (needed string, ok bool) {
	if e, found := errors.AsType[*apiError](err); found && e.Code == "missing_scope" {
		return e.Needed, true
	}
	if e, found := errors.AsType[*callError](err); found && e.code == "missing_scope" {
		return e.needed, true
	}
	return "", false
}

// ScopeFault is the reason, in a person's words, that a call could not be made, when err says Slack refused it for want
// of a scope of the app. ok is false for any other error.
func ScopeFault(err error) (reason string, ok bool) {
	needed, ok := ScopeNeeded(err)
	if !ok {
		return "", false
	}
	return scopeWords(needed), true
}
