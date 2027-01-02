package web

import (
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// decidedHead words a decision on a host as Allowed fonts.example.com for shop-web: the place the choice wrote to, or
// for a dismissal what the card was named by.
func decidedHead(it domain.InboxItem, title string) string {
	t := it.Task
	host := domain.BlockedHosts(it.Blocked)[0].Name()
	switch it.Blocked[0].Decision {
	case domain.AllowedRepo:
		return "Allowed " + host + " for " + t.Repo.Name()
	case domain.DismissedRepo:
		return "Dismissed " + host + " for " + t.Repo.Name()
	case domain.AllowedTaskSpec:
		return "Allowed " + host + " for " + specName(t)
	case domain.AllowedBox:
		if it.Box == nil {
			title = "this Box"
		}
		return "Allowed " + host + " for " + title
	case domain.AllowedForTask:
		return "Allowed " + host + " for " + title
	case domain.Allowed:
		return "Allowed " + host + " in settings"
	case domain.Dismissed, domain.Undecided:
	}
	if t.Spec != nil && !strings.HasPrefix(t.Spec.File, domain.OwnSpecDir) {
		title = specName(t)
	}
	return "Dismissed " + host + " for " + title
}

// byWho names who decided, as you for the reader.
func byWho(by string, me domain.Person, names personNames) string {
	if domain.Person(by) == me {
		return "you"
	}
	return names.label(domain.Person(by))
}
