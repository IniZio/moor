package domain

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// RepositoryLister tells the repositories the product may work on: the ones the forge's app is installed on. A
// forge that cannot answer returns the cause, such as a rate limit, bad credentials or no route to the forge, wrapped
// so a caller can show it.
type RepositoryLister interface {
	Repositories(ctx context.Context) ([]Repo, error)
}

// ErrNoRepositoryList is a read of the repositories before any fetch of them worked.
var ErrNoRepositoryList = errors.New("there is no repository list yet")

// ErrNotConnected is a read of the repositories while the forge's app is not set up, which a person fixes in Connections
// and no retry will.
var ErrNotConnected = errors.New("the GitHub App is not set up")

// RepositoryList is the last good list, FetchedAt zero before one, and Failure why the newest fetch failed, if it did.
// NotConnected says the newest fetch failed because the forge's app is not set up.
type RepositoryList struct {
	Repos        []Repo
	FetchedAt    time.Time
	Failure      string
	NotConnected bool
}

// Note is the one line a person reads about the list: empty while it is fresh, else how old it is and why.
func (l RepositoryList) Note(now time.Time) string {
	switch lead, tail, ok := l.NotConnectedParts(); {
	case l.Failure == "":
		return ""
	case ok:
		return lead + "Connections" + tail
	case l.FetchedAt.IsZero():
		return "There is no repository list yet: " + l.Failure + "."
	}
	return "The repository list is " + age(now.Sub(l.FetchedAt)) + " old: " + l.Failure + "."
}

// NotConnectedParts is the note of a forge that was never set up, cut around the word Connections so a page can link it.
// ok is false once any fetch has worked, or when the failure is something else.
func (l RepositoryList) NotConnectedParts() (lead, tail string, ok bool) {
	if !l.NotConnected || !l.FetchedAt.IsZero() {
		return "", "", false
	}
	return "GitHub is not connected yet. Add the GitHub App in ", " to pick a repository.", true
}

func age(d time.Duration) string {
	switch m := int(d.Minutes()); {
	case m < 1:
		return "under a minute"
	case m == 1:
		return "1 minute"
	case m < 120:
		return fmt.Sprintf("%d minutes", m)
	default:
		return fmt.Sprintf("%d hours", m/60)
	}
}

// NoInstallation says that the app is installed on no repository at all and who can change that.
const NoInstallation = "The app is installed on no repository yet. An organisation owner can add one by installing the app."

// NotInstalled says that the app is not installed on a repository and who can change that.
func NotInstalled(path RepoPath) string {
	return string(path) + " is not a repository the app is installed on. An organisation owner can add it by installing the app there."
}
