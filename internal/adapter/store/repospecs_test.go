package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var specAt = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

func saveSpec(t *testing.T, s *Store, repo domain.Repo, base int, text string) {
	t.Helper()
	v, err := s.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: repo, Base: base, Text: text, Note: "n", By: "mia", At: specAt})
	if err != nil || v.N != base+1 {
		t.Fatalf("save on base %d: %+v, %v", base, v, err)
	}
}

func TestRepoSpecVersionsAreKeptPerRepositoryNewestFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "Oursky/Shop"}
	if _, err := s.LatestRepoSpec(ctx, domain.RepoSettings(shop)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository with no spec: %v", err)
	}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	lower := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	if cur, err := s.LatestRepoSpec(ctx, domain.RepoSettings(lower)); err != nil || cur.N != 2 || cur.Text != "setup: b\n" || cur.SavedBy != "mia" || !cur.SavedAt.Equal(specAt) {
		t.Fatalf("newest %+v, %v", cur, err)
	}
	if all, err := s.RepoSpecVersions(ctx, domain.RepoSettings(shop)); err != nil || len(all) != 2 || all[0].N != 2 || all[1].N != 1 {
		t.Fatalf("versions %+v, %v", all, err)
	}
	saveSpec(t, s, domain.Repo{Host: "github.com", Path: "oursky/other"}, 0, "setup: x\n")
	var sha string
	if err := s.db.QueryRow(ctx, "SELECT sha FROM repo_specs WHERE repo = $1 AND version = 2", shop.Key()).Scan(&sha); err != nil || sha != domain.RepoSpecSha("setup: b\n") {
		t.Fatalf("sha %q, %v", sha, err)
	}
}

func TestARepoSpecSaveOnAnOlderBaseIsRefused(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	_, err := s.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shop, Base: 1, Text: "setup: c\n", By: "mia", At: specAt})
	if !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a save on an older base: %v", err)
	}
}

// setRepoSecret stores the value of the repository's secret name as mia's.
func setRepoSecret(t *testing.T, s *Store, repo domain.Repo, name, cipher string) {
	t.Helper()
	sec := domain.SealedSecret{Key: name, Ciphertext: []byte(cipher), KeyID: "k1", UpdatedAt: specAt}
	if err := s.SetRepoSecret(context.Background(), repo, sec, "mia"); err != nil {
		t.Fatalf("set secret %s: %v", name, err)
	}
}

func TestARepoSecretIsKeptApartFromTheOrgSecretsAndOtherRepositories(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	saveSpec(t, s, shop, 0, "secrets: {}\n")
	setRepoSecret(t, s, shop, "quay", "c1")
	org := domain.SettingsWrite{Base: 0, Text: "x", By: "mia", At: specAt, Secrets: []domain.SealedSecret{{Key: "quay", Ciphertext: []byte("org"), KeyID: "k1", UpdatedAt: specAt}}}
	if _, err := s.SaveSettings(ctx, org); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOrgSecret(ctx, "quay"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Secret(ctx, "quay"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the org secret quay after its delete: %v", err)
	}
	got, err := s.RepoSecret(ctx, domain.RepoSettings(shop), "quay")
	if err != nil || string(got.Ciphertext) != "c1" {
		t.Fatalf("shop's quay after the org save: %q, %v", got.Ciphertext, err)
	}
	if _, err := s.RepoSecret(ctx, domain.RepoSettings(other), "quay"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another repository's quay: %v", err)
	}
}

func TestSettingAndRemovingARepoSecretSavesNoVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "secrets: {}\n")
	setRepoSecret(t, s, shop, "quay", "c1")
	if got, err := s.RepoSecrets(ctx, domain.RepoSettings(shop)); err != nil || len(got) != 1 || got[0].Name != "quay" || !got[0].SetAt.Equal(specAt) {
		t.Fatalf("stored secrets %+v, %v", got, err)
	}
	if err := s.DeleteRepoSecret(ctx, shop, "quay"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RepoSecrets(ctx, domain.RepoSettings(shop)); err != nil || len(got) != 0 {
		t.Fatalf("stored secrets after remove %+v, %v", got, err)
	}
	if err := s.DeleteRepoSecret(ctx, shop, "quay"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removing a secret with no value: %v", err)
	}
	if vs, err := s.RepoSpecVersions(ctx, domain.RepoSettings(shop)); err != nil || len(vs) != 1 {
		t.Fatalf("versions after the secret writes: %d, %v", len(vs), err)
	}
}

func TestARepoSpecSaveKeepsTheValuesOfSecretsItNoLongerNames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "a\n")
	setRepoSecret(t, s, shop, "quay", "c1")
	setRepoSecret(t, s, shop, "npm", "c2")
	if _, err := s.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: shop, Base: 1, Text: "b\n", By: "mia", At: specAt}); err != nil {
		t.Fatal(err)
	}
	got, err := s.RepoSecrets(ctx, domain.RepoSettings(shop))
	if err != nil || len(got) != 2 {
		t.Fatalf("stored secrets after a save that names neither: %+v, %v", got, err)
	}
}

func TestDeletingARepoSpecDropsItsVersionsAndSecretsAndNoOtherRepository(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "Oursky/Shop"}
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	saveSpec(t, s, other, 0, "setup: x\n")
	setRepoSecret(t, s, shop, "quay", "sealed")
	if had, err := s.DeleteRepoSpec(ctx, domain.Repo{Host: "github.com", Path: "oursky/shop"}); err != nil || !had {
		t.Fatalf("delete: %v, %v", had, err)
	}
	if _, err := s.LatestRepoSpec(ctx, domain.RepoSettings(shop)); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the spec is still there: %v", err)
	}
	if chips, err := s.RepoSecrets(ctx, domain.RepoSettings(shop)); err != nil || len(chips) != 0 {
		t.Errorf("secrets left: %v, %v", chips, err)
	}
	if _, err := s.LatestRepoSpec(ctx, domain.RepoSettings(other)); err != nil {
		t.Errorf("another repository lost its spec: %v", err)
	}
	if had, err := s.DeleteRepoSpec(ctx, shop); err != nil || had {
		t.Errorf("a second delete: %v, %v, want no spec and no error", had, err)
	}
}
