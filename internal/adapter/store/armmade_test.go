package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func saveMade(t *testing.T, s *Store, arm domain.TaskID, repo domain.Repo, made domain.ShadowMade) {
	t.Helper()
	if _, err := s.SaveCopy(context.Background(), arm, repo, 0, domain.CopySaved{Made: made, Bundle: []byte("objects")}); err != nil {
		t.Fatal(err)
	}
}

func keep(t *testing.T, s *Store, task domain.TaskID, key string) domain.KeptProposal {
	t.Helper()
	p, _, err := s.KeepProposal(context.Background(), domain.KeptProposal{Task: task, Key: key, Text: "text of " + key})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func keptKeys(ps []domain.KeptProposal) []string {
	var keys []string
	for _, p := range ps {
		keys = append(keys, string(p.Task)+"/"+p.Key)
	}
	return keys
}

// The arm gets every repository it has a copy of, ordered by host then path, each with its branches, their commit
// subjects and its pull requests.
func TestCopiesOfAnArmAreItsRepositoriesInOrderWithWhatItMadeInEach(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	other := domain.Repo{Host: "alpha.example", Path: "zed/last"}
	createArmTask(t, s, "1", "1", shop)
	shopMade := domain.ShadowMade{
		Branches: []domain.ShadowBranch{{Name: "fix", SHA: "a1", Subjects: []string{"second", "first"}}, {Name: "main", SHA: "b2", Subjects: []string{"third"}}},
		Pulls:    []domain.ShadowPull{{Number: 7, Title: "Fix it", Head: "fix", Base: "main", SHA: "a1"}},
	}
	docsMade := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "typo", SHA: "c3", Subjects: []string{"typo"}}}}
	otherMade := domain.ShadowMade{Pulls: []domain.ShadowPull{{Number: 1, Title: "Only a pull request"}}}
	// Saved out of order, so the order read is the store's and not the order written.
	saveMade(t, s, "1", shop, shopMade)
	saveMade(t, s, "1", other, otherMade)
	saveMade(t, s, "1", docs, docsMade)

	got, err := s.CopiesOfArm(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.RepoMade{{Repo: other, Made: otherMade}, {Repo: docs, Made: docsMade}, {Repo: shop, Made: shopMade}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CopiesOfArm is %+v, want %+v", got, want)
	}
}

// A copy of another arm is not the arm's.
func TestCopiesOfAnArmLeaveOutTheCopiesOfOtherArms(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	createArmTask(t, s, "1", "1", shop)
	createArmTask(t, s, "2", "2", shop)
	mine := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "mine", Subjects: []string{"mine"}}}}
	theirs := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "theirs", Subjects: []string{"theirs"}}}}
	saveMade(t, s, "1", shop, mine)
	saveMade(t, s, "2", shop, theirs)
	saveMade(t, s, "2", docs, theirs)

	got, err := s.CopiesOfArm(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.RepoMade{{Repo: shop, Made: mine}}; !reflect.DeepEqual(got, want) {
		t.Errorf("CopiesOfArm is %+v, want %+v", got, want)
	}
	if got, err := s.CopiesOfArm(ctx, "3"); err != nil || len(got) != 0 {
		t.Errorf("an arm with no copy: CopiesOfArm is %+v %v, want none", got, err)
	}
}

// A copy that was seeded and never written holds no branch and no pull request, and the arm made nothing there.
func TestCopiesOfAnArmLeaveOutACopyNothingWasWrittenTo(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	createArmTask(t, s, "1", "1", shop)
	seed := &domain.CopySeed{Refs: map[string]domain.Commit{"refs/heads/main": "abc"}, Newest: 4}
	if _, err := s.SaveCopy(ctx, "1", docs, 0, domain.CopySaved{Seeded: seed}); err != nil {
		t.Fatal(err)
	}
	made := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "fix", Subjects: []string{"fix"}}}}
	saveMade(t, s, "1", shop, made)

	got, err := s.CopiesOfArm(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.RepoMade{{Repo: shop, Made: made}}; !reflect.DeepEqual(got, want) {
		t.Errorf("CopiesOfArm is %+v, want %+v", got, want)
	}
}

// A branch written and then put back on its seed commit has no subject: it is a branch, and it adds no commit.
func TestABranchWithNoSubjectsIsABranchAndAddsNoCommit(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	createArmTask(t, s, "1", "1", shop)
	saveMade(t, s, "1", shop, domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "back", SHA: "seed"}, {Name: "fix", SHA: "new", Subjects: []string{"one"}}}})

	got, err := s.ArmMade(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Branches() != 2 || got.Commits() != 1 || got.Pulls() != 0 {
		t.Errorf("ArmMade has %d branches, %d commits and %d pulls, want 2, 1 and 0", got.Branches(), got.Commits(), got.Pulls())
	}
}

// The proposals of the arm's first task and of a task it started come back oldest first, and those of another arm's
// tasks and of a task with no arm do not.
func TestKeptProposalsOfAnArmAreThoseOfAllItsTasksOldestFirst(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	createArmTask(t, s, "1", "1", shop)
	createArmTask(t, s, "2", "1", shop)
	createArmTask(t, s, "3", "3", shop)
	createArmTask(t, s, "4", "3", shop)
	createArmTask(t, s, "5", "", shop)
	// Kept across the tasks so that the order of the ids is not the order of the tasks.
	first := keep(t, s, "2", "b")
	keep(t, s, "3", "other")
	second := keep(t, s, "1", "a")
	keep(t, s, "5", "none")
	third := keep(t, s, "2", "c")
	keep(t, s, "4", "other too")

	got, err := s.KeptProposalsOfArm(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.KeptProposal{first, second, third}; !reflect.DeepEqual(got, want) {
		t.Errorf("KeptProposalsOfArm is %v, want %v", keptKeys(got), keptKeys(want))
	}
	if got, err := s.KeptProposalsOfArm(ctx, "9"); err != nil || len(got) != 0 {
		t.Errorf("an arm with no task: KeptProposalsOfArm is %v %v, want none", keptKeys(got), err)
	}
}

// ArmMade reads the copies and the proposals of the arm together.
func TestArmMadeHasTheCopiesAndTheProposalsOfTheArm(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	createArmTask(t, s, "1", "1", shop)
	made := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "fix", Subjects: []string{"fix"}}}, Pulls: []domain.ShadowPull{{Number: 3}}}
	saveMade(t, s, "1", shop, made)
	p := keep(t, s, "1", "a")

	got, err := s.ArmMade(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (domain.ArmMade{Repos: []domain.RepoMade{{Repo: shop, Made: made}}, Proposals: []domain.KeptProposal{p}}); !reflect.DeepEqual(got, want) {
		t.Errorf("ArmMade is %+v, want %+v", got, want)
	}
	if got.Commits() != 1 || got.Pulls() != 1 {
		t.Errorf("ArmMade has %d commits and %d pulls, want 1 and 1", got.Commits(), got.Pulls())
	}
}

// A branch the copy started with is told from one the arm made: the store gives the names of the seed's heads, in order,
// and not its tags or its pull request refs. A copy with no seed, or one whose seed holds no head, gives none.
func TestCopiesOfAnArmGiveTheBranchesTheSeedHad(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	shop := domain.Repo{Host: "forge.example", Path: "acme/shop"}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	home := domain.Repo{Host: "forge.example", Path: "acme/home"}
	createArmTask(t, s, "1", "1", shop)
	made := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "main", SHA: "b2", Subjects: []string{"third"}}}}
	seed := &domain.CopySeed{Refs: map[string]domain.Commit{
		"refs/heads/main":        "a1",
		"refs/heads/release/1.0": "a2",
		"refs/tags/v1":           "a3",
		"refs/pull/12/head":      "a4",
	}, Newest: 12}
	tagsOnly := &domain.CopySeed{Refs: map[string]domain.Commit{"refs/tags/v1": "a3", "refs/pull/1/head": "a4"}}
	for repo, saved := range map[domain.Repo]domain.CopySaved{
		shop: {Seeded: seed, Made: made},
		docs: {Made: made},
		home: {Seeded: tagsOnly, Made: made},
	} {
		if _, err := s.SaveCopy(ctx, "1", repo, 0, saved); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.CopiesOfArm(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.RepoMade{
		{Repo: docs, Made: made},
		{Repo: home, Made: made},
		{Repo: shop, Made: made, Seeded: []string{"main", "release/1.0"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CopiesOfArm is %+v, want %+v", got, want)
	}
}
