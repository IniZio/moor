package web

import (
	"context"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// accessActions is the actions of a GitHub access in the order they are told, or none.
func accessActions(a domain.StartAccess) string {
	if len(a.Actions) == 0 {
		return "none"
	}
	words := make([]string, len(a.Actions))
	for i, x := range a.Actions {
		words[i] = string(x)
	}
	return strings.Join(words, ", ")
}

// accessWhy is who decided the access, empty when nothing recorded it. After an applied ask it says that ask set the
// access, and how the task started.
func accessWhy(a domain.StartAccess) string {
	if !a.Changed {
		return accessSource(a)
	}
	if began := accessBegan(a); began != "" {
		return "set by an applied ask, after starting " + began
	}
	return "set by an applied ask"
}

func accessSource(a domain.StartAccess) string {
	switch a.Source {
	case domain.AccessSettings:
		return "from the repository's prompt settings, version " + strconv.Itoa(a.Version)
	case domain.AccessDefault:
		return "the default, as this repository's settings give prompts none"
	case domain.AccessPicked:
		return "picked when it started"
	case domain.AccessSavedTask:
		return "from the saved task"
	case domain.AccessUnknown:
		return ""
	}
	return ""
}

// accessBegan is how the task started, as the end of "after starting".
func accessBegan(a domain.StartAccess) string {
	switch a.Source {
	case domain.AccessSettings:
		return "from the repository's prompt settings, version " + strconv.Itoa(a.Version)
	case domain.AccessDefault:
		return "with the default"
	case domain.AccessPicked:
		return "with the access picked"
	case domain.AccessSavedTask:
		return "from the saved task"
	case domain.AccessUnknown:
		return ""
	}
	return ""
}

// accessView is the GitHub access row of a task's Details, and the line of task_read.
type accessView struct{ Value, Why string }

func startAccessOf(a domain.StartAccess) accessView {
	return accessView{Value: accessActions(a), Why: accessWhy(a)}
}

// taskAccessOf is the GitHub access row of t on a portal whose organisation home is home. A task with no repository of
// its own has nothing there to tell, so the row says so and names each repository it holds access on, with that access.
func taskAccessOf(t domain.Task, rows []domain.EventRow, home domain.Repo) accessView {
	if !t.OwnsNoRepo(home) {
		return startAccessOf(domain.StartAccessOf(t, rows))
	}
	var held []string
	for _, r := range t.Repos {
		if r.Repo != t.Repo {
			held = append(held, string(r.Repo.Path)+": "+accessActions(domain.StartAccess{Actions: r.Actions}))
		}
	}
	return accessView{Value: "no repository of its own", Why: strings.Join(held, " · ")}
}

// Tail is what follows the value: a dot and who decided it, or nothing when nothing recorded it.
func (v accessView) Tail() string {
	if v.Why == "" {
		return ""
	}
	return " · " + v.Why
}

// Line is the view as one line of words.
func (v accessView) Line() string { return v.Value + v.Tail() }

// promptsWords is what a prompt on a repository starts with, and says when its settings give nothing.
func promptsWords(a domain.StartAccess) string {
	if a.Source == domain.AccessDefault {
		return accessActions(a) + ", none set in its prompt settings"
	}
	return accessActions(a)
}

// PromptSettings reads the GitHub access the newest version of a repository's settings gives the prompts started there,
// and that version.
type PromptSettings interface {
	PromptForge(ctx context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error)
}

// promptAccess is what a prompt started on repo takes from the repository's settings, and false when they cannot be
// read or there is no settings service.
func (s *server) promptAccess(ctx context.Context, repo domain.Repo) (domain.StartAccess, bool) {
	if s.deps.PromptSettings == nil {
		return domain.StartAccess{}, false
	}
	grants, version, err := s.deps.PromptSettings.PromptForge(ctx, repo)
	if err != nil {
		return domain.StartAccess{}, false
	}
	return domain.SettingsAccess(repo, grants, version), true
}
