package slack

import (
	"errors"
	"strings"
)

// scopeWords says in a person's words that the Slack app lacks the scope Slack named in a missing_scope answer, and what
// fixes it. Slack names the scopes the call takes, any one of which does, and the words name them all.
func scopeWords(needed string) string {
	if needed == "" {
		return "the Slack app lacks a scope it needs, so someone must add it and reinstall the Slack app"
	}
	return "the Slack app lacks the " + strings.ReplaceAll(needed, ",", " or ") + " scope, so someone must add it and reinstall the Slack app"
}

// lookupFailed is a failed lookup of Slack's, with the reason a person reads when Slack said the app lacks a scope.
func lookupFailed(err error) error {
	if e, ok := errors.AsType[*apiError](err); ok && e.Code == "missing_scope" {
		return failed(scopeWords(e.Needed), err)
	}
	return err
}

// ScopeFault is the reason, in a person's words, that a mention could not be read, when err says Slack refused one of
// its lookups for want of a scope of the app. ok is false for any other error.
func ScopeFault(err error) (reason string, ok bool) {
	if e, found := errors.AsType[*apiError](err); found && e.Code == "missing_scope" {
		return scopeWords(e.Needed), true
	}
	return "", false
}
