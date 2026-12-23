package domain

import "testing"

func branch(name string, subjects ...string) ShadowBranch {
	return ShadowBranch{Name: name, Subjects: subjects}
}

func repoMade(path string, branches []ShadowBranch, pulls int) RepoMade {
	m := ShadowMade{Branches: branches}
	for n := 1; n <= pulls; n++ {
		m.Pulls = append(m.Pulls, ShadowPull{Number: n})
	}
	return RepoMade{Repo: Repo{Host: "forge.example", Path: RepoPath(path)}, Made: m}
}

func TestRepoMadeCountsTheSubjectsOfItsBranchesAsCommits(t *testing.T) {
	for name, tc := range map[string]struct {
		made RepoMade
		want int
	}{
		"nothing":                  {RepoMade{}, 0},
		"a branch with no subject": {repoMade("acme/shop", []ShadowBranch{branch("fix")}, 0), 0},
		"one branch, two commits":  {repoMade("acme/shop", []ShadowBranch{branch("fix", "b", "a")}, 0), 2},
		"two branches":             {repoMade("acme/shop", []ShadowBranch{branch("fix", "b", "a"), branch("main", "c"), branch("empty")}, 0), 3},
		"pull requests add none":   {repoMade("acme/shop", []ShadowBranch{branch("fix", "a")}, 4), 1},
	} {
		if got := tc.made.Commits(); got != tc.want {
			t.Errorf("%s: Commits is %d, want %d", name, got, tc.want)
		}
	}
}

func TestArmMadeSumsWhatItsRepositoriesMade(t *testing.T) {
	for name, tc := range map[string]struct {
		made                     ArmMade
		commits, pulls, branches int
	}{
		"nothing":        {ArmMade{}, 0, 0, 0},
		"proposals only": {ArmMade{Proposals: []KeptProposal{{Key: "a"}}}, 0, 0, 0},
		"one repository": {ArmMade{Repos: []RepoMade{repoMade("acme/shop", []ShadowBranch{branch("fix", "b", "a")}, 1)}}, 2, 1, 1},
		"three repositories": {ArmMade{Repos: []RepoMade{
			repoMade("acme/a", []ShadowBranch{branch("x", "1", "2", "3"), branch("y", "4")}, 2),
			repoMade("acme/b", []ShadowBranch{branch("z")}, 0),
			repoMade("acme/c", nil, 3),
		}}, 4, 5, 3},
	} {
		if got := tc.made.Commits(); got != tc.commits {
			t.Errorf("%s: Commits is %d, want %d", name, got, tc.commits)
		}
		if got := tc.made.Pulls(); got != tc.pulls {
			t.Errorf("%s: Pulls is %d, want %d", name, got, tc.pulls)
		}
		if got := tc.made.Branches(); got != tc.branches {
			t.Errorf("%s: Branches is %d, want %d", name, got, tc.branches)
		}
	}
}

func TestMovedIsTrueOnlyForABranchTheCopyStartedWith(t *testing.T) {
	r := RepoMade{Seeded: []string{"main", "release/1"}}
	for name, tc := range map[string]struct {
		branch string
		want   bool
	}{
		"a seeded branch":              {"main", true},
		"a seeded branch with a slash": {"release/1", true},
		"a new branch":                 {"cover-filter", false},
		"only a prefix of a seeded":    {"mai", false},
		"the case differs":             {"Main", false},
	} {
		if got := r.Moved(branch(tc.branch)); got != tc.want {
			t.Errorf("%s: Moved(%q) is %v, want %v", name, tc.branch, got, tc.want)
		}
	}
	if (RepoMade{}).Moved(branch("main")) {
		t.Error("a copy with no seed started with no branch, so none is moved")
	}
}

func TestNewBranchesLeavesOutTheBranchesTheArmMoved(t *testing.T) {
	for name, tc := range map[string]struct {
		made RepoMade
		want int
	}{
		"nothing":             {RepoMade{}, 0},
		"all new":             {RepoMade{Made: ShadowMade{Branches: []ShadowBranch{branch("a", "1"), branch("b")}}}, 2},
		"no seed, so all new": {RepoMade{Made: ShadowMade{Branches: []ShadowBranch{branch("main", "1")}}}, 1},
		"one moved":           {RepoMade{Seeded: []string{"main"}, Made: ShadowMade{Branches: []ShadowBranch{branch("main", "1", "2"), branch("a", "3")}}}, 1},
		"all moved":           {RepoMade{Seeded: []string{"main", "dev"}, Made: ShadowMade{Branches: []ShadowBranch{branch("main", "1"), branch("dev")}}}, 0},
	} {
		if got := tc.made.NewBranches(); got != tc.want {
			t.Errorf("%s: NewBranches is %d, want %d", name, got, tc.want)
		}
	}
}
