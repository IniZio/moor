package skillpack

import "fmt"

// LockFile pins skills that live in other repositories. It sits in skills/, where a file is no skill of its own.
const LockFile = Dir + "/skills-lock.yaml"

// Pin is one skill of the lock: the folder Path of Repo, as github.com/owner/name, at the full hash Commit,
// placed as Name. Path is "." for the root of the repository.
type Pin struct {
	Repo   string
	Commit string
	Path   string
	Name   string
}

func (p Pin) String() string {
	return fmt.Sprintf("%s from %s at %s", p.Name, p.Repo, p.Commit[:min(7, len(p.Commit))])
}

// Refused is the pack of a pin that is not placed, which says why.
func (p Pin) Refused(reason string) Pack {
	return Pack{Problem: "The pinned skill " + p.String() + " is not placed: " + reason + "."}
}

// ValidName says whether a harness would read a skill of that name.
func ValidName(name string) bool { return skillName.MatchString(name) }
