package domain

import "slices"

// Access is what the task may do on repo: its grant there, else read on a member of reads that ReadListReaches lets it
// read. A member of reads it holds no grant on, a submodule, a pinned skill source or a repository its repository
// settings read, gives read and never push, alerts or any write. Every answer to whether a task may reach a repository
// with its forge credentials comes from here: its token's scope, the repositories its proxy adds them for, the GitHub
// API paths it opens, and what forge_clone checks out.
func (t Task) Access(repo Repo, reads ReadSet) []ForgeAction {
	if g := t.Grant(repo); len(g) > 0 {
		return g
	}
	if t.ReadListReaches(repo) && slices.ContainsFunc(reads.Members, func(m ReadMember) bool { return sameRepo(m.Repo, repo) }) {
		return []ForgeAction{ForgeRead}
	}
	return nil
}

// ReadListReaches is true when the task reads repo, another repository than its own, once it is in the task's read
// set: the task holds an action on its own repository. A task given no GitHub access on its own repository reads no
// other through its read set.
func (t Task) ReadListReaches(repo Repo) bool {
	return !sameRepo(repo, t.Repo) && len(t.Grant(t.Repo)) > 0
}

// GrantedIn lists the repositories the task's forge credentials reach, members of reads first: each Access gives an
// action on.
func (t Task) GrantedIn(reads ReadSet) []Repo {
	var out []Repo
	for _, r := range append(reads.Repos(), t.granted()...) {
		if len(t.Access(r, reads)) > 0 && !slices.ContainsFunc(out, func(o Repo) bool { return sameRepo(o, r) }) {
			out = append(out, r)
		}
	}
	return out
}

// granted are the repositories the task's grants give an action on.
func (t Task) granted() []Repo {
	var out []Repo
	for _, r := range t.Repos {
		if len(r.Actions) > 0 {
			out = append(out, r.Repo)
		}
	}
	return out
}

// ForgeScope is what the task's forge token for repo asks: what Access gives it there needs, nothing when it gives
// none, and for a task a Try measures the same areas to read.
func (t Task) ForgeScope(repo Repo, reads ReadSet) ForgeScope {
	s := ScopeOf(t.Access(repo, reads))
	if t.Measured() {
		return s.ReadOnly()
	}
	return s
}

// ReadListReaches is Task.ReadListReaches as the task's proxy tells it: repo is another repository than the task's own,
// and the policy grants the task's own repository, as Task.GrantedIn does only when the task holds an action there.
func (p Policy) ReadListReaches(repo Repo) bool {
	return !sameRepo(repo, p.Repo) && slices.ContainsFunc(p.Ungranted.Granted, func(r Repo) bool { return sameRepo(r, p.Repo) })
}
