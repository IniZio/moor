package domain

import (
	"fmt"
	"regexp"
	"strings"
)

// CloneCommit is the commit a forge_clone of repo checks out: the one the lock records, or none for a repository it
// records no commit of, whose commit the runner resolves from ref or the default branch's tip. Every start reads the
// commit recorded first, so a ref that names another is refused.
func (l *Lock) CloneCommit(repo Repo, ref string) (Commit, error) {
	c := l.CommitOf(repo)
	if err := RefAt(repo, c, ref); err != nil {
		return "", err
	}
	return c, nil
}

// RefAt refuses ref, asked of repo whose tree is at c, unless it is empty or names c, so a ref never reads another
// commit in place of the one checked out. No c refuses nothing.
func RefAt(repo Repo, c Commit, ref string) error {
	if c == "" || ref == "" || string(c) == ref || (len(ref) >= minCommitPrefix && strings.HasPrefix(string(c), ref)) {
		return nil
	}
	return recordedAt(repo, c)
}

// Cloned records repo's work tree at commit, as forge_clone checked it out, and says whether the lock changed. A
// repository the lock records at another commit is refused.
func (l *Lock) Cloned(repo Repo, commit Commit) (bool, error) {
	for i, r := range l.Repos {
		if r.Repo != repo.String() {
			continue
		}
		if r.Commit != "" && r.Commit != commit {
			return false, recordedAt(repo, r.Commit)
		}
		changed := !r.Tree || r.Commit == ""
		l.Repos[i].Commit, l.Repos[i].Tree = commit, true
		delete(l.Unknown, CommitKey(r.Repo))
		return changed, nil
	}
	l.Repos = append(l.Repos, LockRepo{Repo: repo.String(), Commit: commit, Tree: true})
	return true, nil
}

// minCommitPrefix is the shortest abbreviation of the recorded commit a ref may be.
const minCommitPrefix = 7

func recordedAt(repo Repo, c Commit) error {
	return fmt.Errorf("%w: %s is recorded at %s for this task, so every start of it reads that commit: call forge_clone without ref",
		ErrRefused, shownRepo(repo), string(c)[:min(len(c), 12)])
}

// ParseForgeRef is a branch, tag or commit name of one repository: letters, digits and . _ / - only, so it is never an
// option, a path into a tree or a revision expression that reaches elsewhere.
func ParseForgeRef(s string) (string, error) {
	if !forgeRef.MatchString(s) || len(s) > maxForgeRef || strings.Contains(s, "..") || strings.Contains(s, "//") || strings.HasSuffix(s, "/") {
		return "", fmt.Errorf("%w: %q is not a branch, tag or commit name", ErrRefused, s)
	}
	return s, nil
}

var forgeRef = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._/-]*$`)

const maxForgeRef = 200

// ReadsAdded is each repository changes grant a read of that the task could not read before, in their order.
func (t Task) ReadsAdded(changes []GrantChange) []Repo {
	var out []Repo
	for _, c := range changes {
		if ScopeOf(c.Added).Contents != "" && ScopeOf(t.Grant(c.Repo)).Contents == "" {
			out = append(out, c.Repo)
		}
	}
	return out
}

// CloneLine is the next step once reads of repos are granted mid-run, empty for none: forge_clone checks each out.
func CloneLine(repos []Repo) string {
	switch len(repos) {
	case 0:
		return ""
	case 1:
		return "Call forge_clone for " + shownRepo(repos[0]) + " to check it out at " + Tree(repos[0].Name()) + "."
	}
	names := make([]string, len(repos))
	for i, r := range repos {
		names[i] = shownRepo(r)
	}
	return "Call forge_clone for " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " to check each out under " + Workspace + "."
}
