package repospec_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
)

type memStore struct {
	saved map[string][]domain.SettingsVersion
}

func (m *memStore) LatestRepoSpec(_ context.Context, s domain.SettingsRepo) (domain.SettingsVersion, error) {
	r, _ := s.Repo()
	vs := m.saved[r.Key()]
	if len(vs) == 0 {
		return domain.SettingsVersion{}, domain.ErrNotFound
	}
	return vs[len(vs)-1], nil
}

func (m *memStore) RepoSpecVersions(_ context.Context, s domain.SettingsRepo) ([]domain.SettingsVersion, error) {
	r, _ := s.Repo()
	vs := m.saved[r.Key()]
	out := make([]domain.SettingsVersion, len(vs))
	for i, v := range vs {
		out[len(vs)-1-i] = v
	}
	return out, nil
}

func (m *memStore) SaveRepoSpec(_ context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error) {
	if len(m.saved[w.Repo.Key()]) != w.Base {
		return domain.SettingsVersion{}, domain.ErrStaleSettings
	}
	v := domain.SettingsVersion{N: w.Base + 1, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}
	m.saved[w.Repo.Key()] = append(m.saved[w.Repo.Key()], v)
	return v, nil
}

func (m *memStore) DeleteRepoSpec(_ context.Context, r domain.Repo) (bool, error) {
	had := len(m.saved[r.Key()]) > 0
	delete(m.saved, r.Key())
	return had, nil
}

func (m *memStore) SetRepoSecret(context.Context, domain.Repo, domain.SealedSecret, domain.Person) error {
	return errors.New("no secrets in this store")
}

func (m *memStore) DeleteRepoSecret(context.Context, domain.Repo, string) error {
	return errors.New("no secrets in this store")
}

func (m *memStore) RepoSecret(context.Context, domain.SettingsRepo, string) (domain.SealedSecret, error) {
	return domain.SealedSecret{}, domain.ErrNotFound
}

func (m *memStore) RepoSecrets(context.Context, domain.SettingsRepo) ([]domain.SecretChip, error) {
	return nil, nil
}

type stubParser struct{}

func (stubParser) Parse(text string) (domain.RepoSpec, error) {
	if strings.Contains(text, "bad") {
		return domain.RepoSpec{}, &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 1, Message: "bad"}}}
	}
	return domain.RepoSpec{Setup: strings.TrimPrefix(text, "setup: ")}, nil
}

func (p stubParser) Read(text string) (domain.RepoSpec, string, error) {
	spec, err := p.Parse(text)
	return spec, text, err
}

type clock struct{}

func (clock) Now() time.Time { return time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC) }

var repo = domain.Repo{Host: "github.com", Path: "oursky/shop"}

func fixture() *repospec.Service {
	return repospec.New(&memStore{saved: map[string][]domain.SettingsVersion{}}, stubParser{}, clock{}, org{}, nil, "")
}

func save(s *repospec.Service, r domain.Repo, base int, text string) (domain.SettingsSaved, error) {
	saved, err := s.Save(context.Background(), domain.RepoSpecSave{Repo: r, SettingsSave: domain.SettingsSave{Base: base, Text: text, By: "mia"}})
	if err != nil {
		return saved, fmt.Errorf("save: %w", err)
	}
	return saved, nil
}

func countKind(diff []domain.DiffLine, kind domain.DiffKind) int {
	n := 0
	for _, l := range diff {
		if l.Kind == kind {
			n++
		}
	}
	return n
}

func TestARepositoryWithNoSpecShowsVersionZeroAndNoText(t *testing.T) {
	cur, err := fixture().Current(context.Background(), domain.RepoSettings(repo))
	if err != nil || cur.N != 0 || cur.Text != "" {
		t.Fatalf("%+v, %v", cur, err)
	}
}

func TestASaveBasedOnAnOlderVersionIsRefusedWithTheNewest(t *testing.T) {
	s := fixture()
	for i, text := range []string{"setup: a", "setup: b"} {
		if _, err := save(s, repo, i, text); err != nil {
			t.Fatal(err)
		}
	}
	_, err := save(s, repo, 1, "setup: c")
	var stale *domain.StaleSettingsError
	if !errors.As(err, &stale) || stale.Newest != 2 {
		t.Fatalf("got %v, want a stale refusal naming v2", err)
	}
	if cur, _ := s.Current(context.Background(), domain.RepoSettings(repo)); cur.Text != "setup: b" {
		t.Fatalf("a refused save changed the spec to %q", cur.Text)
	}
}

func TestSpecsOfTwoRepositoriesAreVersionedApart(t *testing.T) {
	s := fixture()
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	if _, err := save(s, repo, 0, "setup: a"); err != nil {
		t.Fatal(err)
	}
	if got, err := save(s, other, 0, "setup: b"); err != nil || got.Version.N != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestAnInvalidSpecIsNotSavedAndCheckListsItsProblems(t *testing.T) {
	s := fixture()
	_, err := save(s, repo, 0, "bad")
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	if got, err := s.Check(context.Background(), "bad"); err != nil || len(got) != 1 || got[0].Line != 1 {
		t.Fatalf("check %v %v", got, err)
	}
	if got, err := s.Check(context.Background(), "setup: ok"); err != nil || len(got) != 0 {
		t.Fatalf("check %v %v", got, err)
	}
	if cur, _ := s.Current(context.Background(), domain.RepoSettings(repo)); cur.N != 0 {
		t.Fatalf("version %d", cur.N)
	}
}

func TestSavingTheSameTextMakesNoVersion(t *testing.T) {
	s := fixture()
	if _, err := save(s, repo, 0, "setup: a"); err != nil {
		t.Fatal(err)
	}
	got, err := save(s, repo, 1, "setup: a")
	if err != nil || !got.Unchanged || got.Version.N != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestHistoryListsNewestFirstEachAsADiffOnTheOneBefore(t *testing.T) {
	s := fixture()
	for i, text := range []string{"setup: a", "setup: b"} {
		if _, err := save(s, repo, i, text); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.History(context.Background(), domain.RepoSettings(repo))
	if err != nil || len(h) != 2 || h[0].N != 2 || h[1].N != 1 {
		t.Fatalf("%+v, %v", h, err)
	}
	if added, removed := countKind(h[0].Diff, domain.DiffAdded), countKind(h[0].Diff, domain.DiffRemoved); added != 1 || removed != 1 {
		t.Fatalf("v2 diff %+v", h[0].Diff)
	}
	if len(h[1].Diff) != 1 || h[1].Diff[0].Kind != domain.DiffAdded {
		t.Fatalf("v1 diff %+v", h[1].Diff)
	}
}

func TestTheShaOfASpecIsTheSHA256OfItsText(t *testing.T) {
	if got := domain.RepoSpecSha("setup: a\n"); len(got) != 64 {
		t.Fatalf("%q", got)
	}
}

func TestRemoveDropsTheSpecAndSaysNotFoundForARepositoryWithNone(t *testing.T) {
	s := fixture()
	if err := s.Remove(context.Background(), repo); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository with no spec: %v", err)
	}
	if _, err := save(s, repo, 0, "setup: a\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(context.Background(), repo); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if cur, err := s.Current(context.Background(), domain.RepoSettings(repo)); err != nil || cur.N != 0 {
		t.Errorf("the spec is still there: %+v, %v", cur, err)
	}
}
