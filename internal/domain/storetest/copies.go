package storetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// CopyStore keeps the stored copy of each repository of an arm run, one row for each, with a version that makes a
// save from a stale read fail. It mirrors what the shadow forge of a proxy saves to and loads from.
type CopyStore interface {
	// LoadCopy is the copy of the repository of the arm run with its version, and whether that version is above
	// after. A copy nobody saved has version 0.
	LoadCopy(ctx context.Context, arm domain.TaskID, repo domain.Repo, after int64) (domain.CopySaved, bool, error)
	// SaveCopy stores c as version read+1 when the stored version is read, and gives that version. Otherwise it
	// gives a *domain.CopyMovedError with the stored version. A c with less than the stored copy is refused with
	// domain.ErrShadowShrinks.
	SaveCopy(ctx context.Context, arm domain.TaskID, repo domain.Repo, read int64, c domain.CopySaved) (int64, error)
}

// CopySubject is one empty copy store, and a way to make the task whose id an arm run names, which a database
// requires and a memory does not.
type CopySubject struct {
	Store CopyStore
	Arm   func(t *testing.T, id domain.TaskID)
}

// RunCopies runs every stored copy case on a fresh subject.
func RunCopies(t *testing.T, fresh func(t *testing.T) CopySubject) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, CopySubject)
	}{
		{"a copy nobody saved has version 0", copyUnsaved},
		{"a first save gives version 1 and reads back whole", copyFirstSave},
		{"a save that read the stored version gives the next one", copyNextVersion},
		{"a save from an older read is refused and changes nothing", copyMoved},
		{"two first saves at once leave exactly one winner", copyRace},
		{"a save that drops a branch or a pull request is refused", copyShrinks},
		{"a save that keeps what was there and adds is accepted", copyGrows},
		{"seeded is kept from the first save that sends one", copySeeded},
		{"one repository in two spellings is one row", copySpellings},
		{"arms and repositories keep their own copies", copyApart},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := fresh(t)
			s.Arm(t, "arm-1")
			s.Arm(t, "arm-2")
			c.run(t, s)
		})
	}
}

var (
	copyShop = domain.Repo{Host: "github.com", Path: "acme/shop"}
	copyHome = domain.Repo{Host: "github.com", Path: "acme/home"}
)

func copyOf(branch, sha string) domain.CopySaved {
	return domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: branch, SHA: sha}}}}
}

func loadCopy(t *testing.T, s CopyStore, arm domain.TaskID, repo domain.Repo, after int64) (domain.CopySaved, bool) {
	t.Helper()
	c, newer, err := s.LoadCopy(context.Background(), arm, repo, after)
	if err != nil {
		t.Fatalf("load the copy of %s: %v", repo, err)
	}
	return c, newer
}

func saveCopy(t *testing.T, s CopyStore, arm domain.TaskID, repo domain.Repo, read int64, c domain.CopySaved) int64 {
	t.Helper()
	v, err := s.SaveCopy(context.Background(), arm, repo, read, c)
	if err != nil {
		t.Fatalf("save the copy of %s after reading %d: %v", repo, read, err)
	}
	return v
}

func copyUnsaved(t *testing.T, s CopySubject) {
	c, newer := loadCopy(t, s.Store, "arm-1", copyShop, 0)
	if newer || c.Version != 0 || c.Seeded != nil || !c.Made.Empty() {
		t.Errorf("an unsaved copy loads as %+v, newer %v, want version 0 and nothing newer", c, newer)
	}
}

func copyFirstSave(t *testing.T, s CopySubject) {
	want := domain.CopySaved{
		Seeded: &domain.CopySeed{Refs: map[string]domain.Commit{"refs/heads/main": "c0ffee", "refs/tags/v1": "bada55"}, Newest: 90},
		Made:   domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "deps/lodash", SHA: "abc", Subjects: []string{"Bump lodash"}}}},
		Bundle: []byte("objects"),
	}
	if v := saveCopy(t, s.Store, "arm-1", copyShop, 0, want); v != 1 {
		t.Fatalf("a first save gave version %d, want 1", v)
	}
	want.Version = 1
	got, newer := loadCopy(t, s.Store, "arm-1", copyShop, 0)
	if !newer || !reflect.DeepEqual(got, want) {
		t.Errorf("load after 0 gave %+v newer %v, want %+v newer", got, newer, want)
	}
	if got, newer := loadCopy(t, s.Store, "arm-1", copyShop, 1); newer || got.Version != 1 {
		t.Errorf("load after 1 gave version %d newer %v, want nothing newer", got.Version, newer)
	}
}

func copyNextVersion(t *testing.T, s CopySubject) {
	saveCopy(t, s.Store, "arm-1", copyShop, 0, copyOf("a", "1"))
	more := domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "a", SHA: "1"}, {Name: "b", SHA: "2"}}}}
	if v := saveCopy(t, s.Store, "arm-1", copyShop, 1, more); v != 2 {
		t.Fatalf("a save that read 1 gave version %d, want 2", v)
	}
	if got, newer := loadCopy(t, s.Store, "arm-1", copyShop, 1); !newer || got.Version != 2 || len(got.Made.Branches) != 2 {
		t.Errorf("load after 1 gave %+v newer %v, want version 2 with both branches", got, newer)
	}
}

func copyMoved(t *testing.T, s CopySubject) {
	ctx := context.Background()
	saveCopy(t, s.Store, "arm-1", copyShop, 0, copyOf("a", "1"))
	saveCopy(t, s.Store, "arm-1", copyShop, 1, copyOf("a", "2"))
	kept, _ := loadCopy(t, s.Store, "arm-1", copyShop, 0)
	for name, read := range map[string]int64{"an older version": 1, "a first save": 0, "a version ahead": 5} {
		_, err := s.Store.SaveCopy(ctx, "arm-1", copyShop, read, copyOf("a", "3"))
		var moved *domain.CopyMovedError
		if !errors.Is(err, domain.ErrCopyMoved) || !errors.As(err, &moved) || moved.Stored != 2 {
			t.Errorf("%s: the save gave %v, want the moved error with stored version 2", name, err)
		}
	}
	if got, _ := loadCopy(t, s.Store, "arm-1", copyShop, 0); !reflect.DeepEqual(got, kept) {
		t.Errorf("refused saves changed the copy to %+v, want %+v", got, kept)
	}
	_, err := s.Store.SaveCopy(ctx, "arm-1", copyHome, 3, copyOf("a", "1"))
	var moved *domain.CopyMovedError
	if !errors.As(err, &moved) || moved.Stored != 0 {
		t.Errorf("a save that read 3 of an unsaved copy gave %v, want the moved error with stored version 0", err)
	}
}

func copyRace(t *testing.T, s CopySubject) {
	for round := range 20 {
		repo := domain.Repo{Host: "github.com", Path: domain.RepoPath("acme/race" + string(rune('a'+round)))}
		if wins := raceRound(t, s.Store, repo, round); wins != 1 {
			t.Fatalf("round %d: %d first saves won, want exactly 1", round, wins)
		}
		if got, _ := loadCopy(t, s.Store, "arm-1", repo, 0); got.Version != 1 || len(got.Made.Branches) != 1 {
			t.Fatalf("round %d: the stored copy is %+v, want the winner's alone at version 1", round, got)
		}
	}
}

// raceRound makes two first saves of the copy start together and counts the ones that won.
func raceRound(t *testing.T, s CopyStore, repo domain.Repo, round int) int {
	results, versions := firstSavesAtOnce(s, repo)
	wins := 0
	for i, err := range results {
		won, problem := raceOutcome(err, versions[i])
		if won {
			wins++
		}
		if problem != "" {
			t.Errorf("round %d: %s", round, problem)
		}
	}
	return wins
}

// raceOutcome says whether a first save that raced another won, and what is wrong with its answer when it neither won
// nor lost as it must, with the stored version 1.
func raceOutcome(err error, version int64) (bool, string) {
	var moved *domain.CopyMovedError
	switch {
	case err == nil && version == 1:
		return true, ""
	case err == nil:
		return false, fmt.Sprintf("a first save gave version %d, want 1", version)
	case !errors.As(err, &moved) || moved.Stored != 1:
		return false, fmt.Sprintf("the losing save gave %v, want the moved error with stored version 1", err)
	}
	return false, ""
}

// firstSavesAtOnce makes two first saves of a copy start together, each with a branch of its own.
func firstSavesAtOnce(s CopyStore, repo domain.Repo) ([]error, []int64) {
	results := make([]error, 2)
	versions := make([]int64, 2)
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(2)
	done.Add(2)
	for i := range 2 {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			versions[i], results[i] = s.SaveCopy(context.Background(), "arm-1", repo, 0, copyOf("b"+string(rune('0'+i)), "c"))
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	return results, versions
}

func copyShrinks(t *testing.T, s CopySubject) {
	pull := domain.ShadowPull{Number: 91, Title: "Bump", Comments: []domain.ShadowNote{{ID: 1, Body: "ok"}}, Reviews: []domain.ShadowNote{{ID: 2, State: "APPROVED"}}}
	first := domain.CopySaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "a", SHA: "1"}}, Pulls: []domain.ShadowPull{pull}}, Bundle: []byte("objects")}
	saveCopy(t, s.Store, "arm-1", copyShop, 0, first)
	kept, _ := loadCopy(t, s.Store, "arm-1", copyShop, 0)
	fewerComments, fewerReviews := pull, pull
	fewerComments.Comments, fewerReviews.Reviews = nil, nil
	for name, less := range map[string]domain.ShadowMade{
		"no branch":    {Pulls: []domain.ShadowPull{pull}},
		"no pull":      {Branches: first.Made.Branches},
		"no comment":   {Branches: first.Made.Branches, Pulls: []domain.ShadowPull{fewerComments}},
		"no review":    {Branches: first.Made.Branches, Pulls: []domain.ShadowPull{fewerReviews}},
		"nothing made": {},
	} {
		if _, err := s.Store.SaveCopy(context.Background(), "arm-1", copyShop, 1, domain.CopySaved{Made: less}); !errors.Is(err, domain.ErrShadowShrinks) {
			t.Errorf("a save with %s gave %v, want domain.ErrShadowShrinks", name, err)
		}
	}
	if got, _ := loadCopy(t, s.Store, "arm-1", copyShop, 0); !reflect.DeepEqual(got, kept) {
		t.Errorf("refused saves changed the copy to %+v, want %+v", got, kept)
	}
}

func copyGrows(t *testing.T, s CopySubject) {
	first := copyOf("a", "1")
	saveCopy(t, s.Store, "arm-1", copyShop, 0, first)
	more := domain.CopySaved{Made: domain.ShadowMade{Branches: first.Made.Branches, Pulls: []domain.ShadowPull{{Number: 91}}}, Bundle: []byte("more")}
	if v := saveCopy(t, s.Store, "arm-1", copyShop, 1, more); v != 2 {
		t.Fatalf("a save that adds a pull request gave version %d, want 2", v)
	}
}

func copySeeded(t *testing.T, s CopySubject) {
	first := &domain.CopySeed{Refs: map[string]domain.Commit{"refs/heads/main": "c0ffee"}, Newest: 90}
	other := &domain.CopySeed{Refs: map[string]domain.Commit{"refs/heads/main": "deadbeef"}, Newest: 95}
	one := copyOf("a", "1")
	one.Seeded = first
	saveCopy(t, s.Store, "arm-1", copyShop, 0, one)
	two := copyOf("a", "2")
	two.Seeded = other
	saveCopy(t, s.Store, "arm-1", copyShop, 1, two)
	three := copyOf("a", "3")
	saveCopy(t, s.Store, "arm-1", copyShop, 2, three)
	if got, _ := loadCopy(t, s.Store, "arm-1", copyShop, 0); got.Version != 3 || !reflect.DeepEqual(got.Seeded, first) {
		t.Errorf("after three saves the copy is version %d seeded %+v, want 3 and the first one's %+v", got.Version, got.Seeded, first)
	}

	saveCopy(t, s.Store, "arm-1", copyHome, 0, copyOf("a", "1"))
	late := copyOf("a", "2")
	late.Seeded = other
	saveCopy(t, s.Store, "arm-1", copyHome, 1, late)
	saveCopy(t, s.Store, "arm-1", copyHome, 2, func() domain.CopySaved { c := copyOf("a", "3"); c.Seeded = first; return c }())
	if got, _ := loadCopy(t, s.Store, "arm-1", copyHome, 0); !reflect.DeepEqual(got.Seeded, other) {
		t.Errorf("a copy first saved with no seed takes %+v from the first save that sends one, has %+v", other, got.Seeded)
	}
}

func copySpellings(t *testing.T, s CopySubject) {
	upper := domain.Repo{Host: "GitHub.com", Path: "Acme/Shop"}
	if v := saveCopy(t, s.Store, "arm-1", upper, 0, copyOf("a", "1")); v != 1 {
		t.Fatalf("a first save gave version %d, want 1", v)
	}
	lower := domain.Repo{Host: "github.com", Path: "acme/shop"}
	got, newer := loadCopy(t, s.Store, "arm-1", lower, 0)
	if !newer || got.Version != 1 {
		t.Errorf("the lower-case spelling loads version %d newer %v, want the row saved as Acme/Shop", got.Version, newer)
	}
	if v := saveCopy(t, s.Store, "arm-1", lower, 1, copyOf("a", "2")); v != 2 {
		t.Errorf("a save in the other spelling gave version %d, want 2 on the same row", v)
	}
	if _, err := s.Store.SaveCopy(context.Background(), "arm-1", upper, 0, copyOf("a", "3")); !errors.Is(err, domain.ErrCopyMoved) {
		t.Errorf("a first save in the first spelling gave %v, want the moved error: the row exists", err)
	}
}

func copyApart(t *testing.T, s CopySubject) {
	saveCopy(t, s.Store, "arm-1", copyShop, 0, copyOf("a", "1"))
	if got, newer := loadCopy(t, s.Store, "arm-2", copyShop, 0); newer || got.Version != 0 {
		t.Errorf("another arm loads %+v newer %v, want its own empty copy", got, newer)
	}
	if got, newer := loadCopy(t, s.Store, "arm-1", copyHome, 0); newer || got.Version != 0 {
		t.Errorf("another repository loads %+v newer %v, want its own empty copy", got, newer)
	}
	if v := saveCopy(t, s.Store, "arm-2", copyShop, 0, copyOf("z", "9")); v != 1 {
		t.Errorf("a first save by another arm gave version %d, want 1", v)
	}
}
