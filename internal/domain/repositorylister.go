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

// RepositoryList is the last good list, FetchedAt zero before one, and Failure why the newest fetch failed, if it did.
type RepositoryList struct {
	Repos     []Repo
	FetchedAt time.Time
	Failure   string
}

// Note is the one line a person reads about the list: empty while it is fresh, else how old it is and why.
func (l RepositoryList) Note(now time.Time) string {
	switch {
	case l.Failure == "":
		return ""
	case l.FetchedAt.IsZero():
		return "There is no repository list yet: " + l.Failure + "."
	}
	return "The repository list is " + age(now.Sub(l.FetchedAt)) + " old: " + l.Failure + "."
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

// NotInstalled says that the app is not installed on a repository and who can change that.
func NotInstalled(path RepoPath) string {
	return string(path) + " is not a repository the app is installed on. An organisation owner can add it by installing the app there."
}
