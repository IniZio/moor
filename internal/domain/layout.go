package domain

import (
	"path"
	"slices"
	"strings"
)

// Layout is where a task's work trees live. Its start record fixes it at the first start, so every later start, Box
// and command finds the trees where the task's pinned images expect them.
type Layout string

const (
	// LayoutRoot is one work tree, the run's repository, at Workspace: every task recorded before prefetch.
	LayoutRoot Layout = ""
	// LayoutPerRepo gives each repository the task could read at its first start its own tree at Workspace/<name>.
	LayoutPerRepo Layout = "per-repo"
)

// MachineLayout is the layout a machine's runner lays a new task's trees out in, as its protocol at its last link
// gave. A machine that has not linked since layouts were recorded is unknown, which is not the root.
type MachineLayout string

const (
	MachineLayoutUnknown MachineLayout = ""
	MachineLayoutRoot    MachineLayout = "root"
	MachineLayoutPerRepo MachineLayout = "per-repo"
)

// MachineLayoutOf is the machine layout of a runner that lays new tasks out in l.
func MachineLayoutOf(l Layout) MachineLayout {
	if l == LayoutPerRepo {
		return MachineLayoutPerRepo
	}
	return MachineLayoutRoot
}

// Layout is the task layout the machine's runner gives, false while it is unknown.
func (m MachineLayout) Layout() (Layout, bool) {
	switch m {
	case MachineLayoutRoot:
		return LayoutRoot, true
	case MachineLayoutPerRepo:
		return LayoutPerRepo, true
	case MachineLayoutUnknown:
	}
	return LayoutRoot, false
}

// Workspace is the directory a task's work trees live under, on its desk and in each of its Boxes.
const Workspace = "/workspace"

// Dir is the directory below Workspace of repo's work tree under the layout.
func (l Layout) Dir(repo Repo) string {
	if l == LayoutPerRepo {
		return repo.Name()
	}
	return ""
}

// CheckoutDetail is a checkout note's detail for the work tree in dir: what the checkout gave or git's reason it
// failed, after the directory when the tree has one.
func CheckoutDetail(dir, what string) string {
	if dir == "" {
		return what
	}
	return dir + ": " + what
}

// CheckoutOf reads a checkout note's detail under the layout: the work tree's directory, and what CheckoutDetail joined to it.
func (l Layout) CheckoutOf(detail string) (dir, what string) {
	if l != LayoutPerRepo {
		return "", detail
	}
	dir, what, _ = strings.Cut(detail, ": ")
	return dir, what
}

// Tree is the path of the work tree in dir below Workspace.
func Tree(dir string) string { return path.Join(Workspace, dir) }

// Layout is the task's layout as its start record holds it, LayoutRoot before it has one.
func (t Task) Layout() Layout {
	if t.Lock == nil {
		return LayoutRoot
	}
	return t.Lock.Layout
}

// Prefetched is the repositories whose trees a per-repository start brings in: each one its start record gives a
// tree, the run repository first, then the others in the task's order. LayoutRoot prefetches none.
func (t Task) Prefetched() []Repo {
	if t.Layout() != LayoutPerRepo {
		return nil
	}
	repos := []Repo{t.Repo}
	for _, r := range t.Repos {
		if r.Repo != t.Repo {
			repos = append(repos, r.Repo)
		}
	}
	return slices.DeleteFunc(repos, func(r Repo) bool { return !t.Lock.TreeOf(r) })
}

// BoxHoldsNoRepo tells whether the task's Boxes start with no checkout of a repository: a tree per repository, and none of
// the run repository.
func (t Task) BoxHoldsNoRepo() bool { return t.Layout() == LayoutPerRepo && t.BoxDir() == "" }

// BoxDir is the directory below Workspace that the task's Box commands and setup line start in: the run repository's
// tree when the task has one there, else Workspace itself.
func (t Task) BoxDir() string {
	if !slices.Contains(t.Prefetched(), t.Repo) {
		return ""
	}
	return t.Layout().Dir(t.Repo)
}
