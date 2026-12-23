package domain

// RepoMade is one repository of an arm's copy and what the arm wrote in it.
type RepoMade struct {
	Repo Repo
	Made ShadowMade
}

// Commits is the number of commits the arm pushed to the repository: the subjects of all its branches. A branch put
// back on its seed commit is a branch and has none.
func (r RepoMade) Commits() int {
	n := 0
	for _, b := range r.Made.Branches {
		n += len(b.Subjects)
	}
	return n
}

// ArmMade is everything one arm of a Try made: what it wrote in its copy of each repository, and the proposals its
// tasks kept.
type ArmMade struct {
	Repos     []RepoMade
	Proposals []KeptProposal
}

// Commits is the number of commits the arm pushed, over all its repositories.
func (a ArmMade) Commits() int {
	n := 0
	for _, r := range a.Repos {
		n += r.Commits()
	}
	return n
}

// Pulls is the number of pull requests the arm opened, over all its repositories.
func (a ArmMade) Pulls() int {
	n := 0
	for _, r := range a.Repos {
		n += len(r.Made.Pulls)
	}
	return n
}

// Branches is the number of branches the arm pushed, over all its repositories.
func (a ArmMade) Branches() int {
	n := 0
	for _, r := range a.Repos {
		n += len(r.Made.Branches)
	}
	return n
}
