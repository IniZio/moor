package domain

// ShadowMade is what a task a Try measures made on its shadow forge: the branches it pushed and the pull requests it
// opened, none of which reached the forge.
type ShadowMade struct {
	Branches []ShadowBranch
	Pulls    []ShadowPull
}

// ShadowBranch is a branch a measured task pushed: its name and the subjects of its commits past the default branch,
// newest first.
type ShadowBranch struct {
	Name     string
	Subjects []string
}

// ShadowPull is a pull request a measured task opened on its shadow forge, with its diff against its base and the
// comments and reviews it got there.
type ShadowPull struct {
	Number                        int
	Title, Head, Base, Body, Diff string
	Comments, Reviews             []ShadowNote
}

// ShadowNote is a comment, or a review with its state, on a shadow pull request.
type ShadowNote struct {
	Body, State string
}

// Pull is the pull request numbered n, false when the task opened none of that number.
func (m ShadowMade) Pull(n int) (ShadowPull, bool) {
	for _, p := range m.Pulls {
		if p.Number == n {
			return p, true
		}
	}
	return ShadowPull{}, false
}

// Empty is true when the task made nothing on its shadow.
func (m ShadowMade) Empty() bool { return len(m.Branches)+len(m.Pulls) == 0 }
