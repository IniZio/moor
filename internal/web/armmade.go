package web

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// armMadeView is what an arm of a Try made, as the panel draws it.
type armMadeView struct {
	// Sum counts the commits and the pull requests of every repository, also one the reader does not see. It is empty
	// when the arm made neither.
	Sum   string
	Repos []armRepoView
}

// armRepoView is one repository of the arm's copy. A repository the reader does not see holds its name and its sum
// only, so the template has no branch, subject or pull request to leak.
type armRepoView struct {
	Name, Sum string
	Seen      bool
	Branches  []armBranchView
	Pulls     []armPullView
}

type armBranchView struct {
	Name, Note string
	Subjects   []string
}

type armPullView struct{ Label, Href, Note string }

// armMadeOf is the panel of what the arm made, for the task whose page shows it. A repository the reader does not see
// (sees says no) gets its name and counts.
func armMadeOf(task domain.TaskID, made domain.ArmMade, sees func(domain.Repo) bool) armMadeView {
	v := armMadeView{Sum: countsLine(0, made.Commits(), made.Pulls())}
	for _, r := range made.Repos {
		rv := armRepoView{Name: string(r.Repo.Path), Sum: countsLine(r.NewBranches(), r.Commits(), len(r.Made.Pulls)), Seen: sees(r.Repo)}
		if rv.Seen {
			for _, b := range r.Made.Branches {
				rv.Branches = append(rv.Branches, armBranchView{Name: b.Name, Note: branchNote(r.Moved(b), len(b.Subjects)), Subjects: b.Subjects})
			}
			for _, p := range r.Made.Pulls {
				rv.Pulls = append(rv.Pulls, armPullView{
					Label: "#" + strconv.Itoa(p.Number) + " " + p.Title,
					Href:  repoPullHref(task, r.Repo, p.Number),
					Note:  pullNote(p),
				})
			}
		}
		v.Repos = append(v.Repos, rv)
	}
	return v
}

// countsLine joins the counts above zero with a dot: "1 branch · 2 commits · 1 pull request".
func countsLine(branches, commits, pulls int) string {
	var parts []string
	for _, c := range []compareCount{{Noun: "branch", N: branches}, {Noun: "commit", N: commits}, {Noun: "pull request", N: pulls}} {
		if c.N > 0 {
			parts = append(parts, plural(c.N, c.Noun))
		}
	}
	return strings.Join(parts, " · ")
}

// branchNote says how many commits the arm put on a branch, and "moved by" when the copy started with the branch.
func branchNote(moved bool, commits int) string {
	switch {
	case moved && commits == 0:
		return "moved"
	case moved:
		return "moved by " + plural(commits, "commit")
	case commits == 0:
		return "no commits"
	}
	return plural(commits, "commit")
}

// pullNote is the head into the base, then the comments and the reviews above zero.
func pullNote(p domain.ShadowPull) string {
	note := p.Head + " into " + p.Base
	if n := len(p.Comments); n > 0 {
		note += " · " + plural(n, "comment")
	}
	if n := len(p.Reviews); n > 0 {
		note += " · " + plural(n, "review")
	}
	return note
}

// repoPullHref is the page of a pull request of any repository of the arm's copy, reached through a task of the arm.
func repoPullHref(task domain.TaskID, repo domain.Repo, n int) string {
	segs := strings.Split(string(repo.Path), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "/tasks/" + url.PathEscape(string(task)) + "/shadow/" + strings.Join(segs, "/") + "/pulls/" + strconv.Itoa(n)
}
