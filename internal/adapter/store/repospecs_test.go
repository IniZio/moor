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
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "Oursky/Shop"}
	if _, err := s.LatestRepoSpec(ctx, shop); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository with no spec: %v", err)
	}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	lower := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	if cur, err := s.LatestRepoSpec(ctx, lower); err != nil || cur.N != 2 || cur.Text != "setup: b\n" || cur.SavedBy != "mia" || !cur.SavedAt.Equal(specAt) {
		t.Fatalf("newest %+v, %v", cur, err)
	}
	if all, err := s.RepoSpecVersions(ctx, shop); err != nil || len(all) != 2 || all[0].N != 2 || all[1].N != 1 {
		t.Fatalf("versions %+v, %v", all, err)
	}
	saveSpec(t, s, domain.Repo{Host: "github.com", Path: "oursky/other"}, 0, "setup: x\n")
	var sha string
	if err := s.db.QueryRow(ctx, "SELECT sha FROM repo_specs WHERE repo = $1 AND version = 2", shop.Key()).Scan(&sha); err != nil || sha != domain.RepoSpecSha("setup: b\n") {
		t.Fatalf("sha %q, %v", sha, err)
	}
}

func TestARepoSpecSaveOnAnOlderBaseIsRefused(t *testing.T) {
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "setup: a\n")
	saveSpec(t, s, shop, 1, "setup: b\n")
	_, err := s.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shop, Base: 1, Text: "setup: c\n", By: "mia", At: specAt})
	if !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a save on an older base: %v", err)
	}
}

func repoSecret(name, cipher string) *domain.SealedSecret {
	return &domain.SealedSecret{Key: name, Ciphertext: []byte(cipher), KeyID: "k1", UpdatedAt: specAt}
}

// writeSecret writes w, noted as a set of its secret by mia.
func writeSecret(t *testing.T, s *Store, w domain.RepoSecretWrite) domain.SettingsVersion {
	t.Helper()
	w.Note, w.By, w.At = "set "+w.Name, "mia", specAt
	v, err := s.WriteRepoSecret(context.Background(), w)
	if err != nil {
		t.Fatalf("write secret %s on base %d: %v", w.Name, w.Base, err)
	}
	return v
}

func TestARepoSecretIsKeptApartFromTheOrgSecretsAndOtherRepositories(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	saveSpec(t, s, shop, 0, "secrets: {}\n")
	writeSecret(t, s, domain.RepoSecretWrite{Repo: shop, Base: 1, Text: "secrets: {}\n", Name: "quay", Sealed: repoSecret("quay", "c1")})
	org := domain.SettingsWrite{Base: 0, Text: "x", By: "mia", At: specAt, Keep: []string{"quay"}, Secrets: []domain.SealedSecret{{Key: "quay", Ciphertext: []byte("org"), KeyID: "k1", UpdatedAt: specAt}}}
	if _, err := s.SaveSettings(ctx, org); err != nil {
		t.Fatal(err)
	}
	org.Base, org.Keep, org.Secrets = 1, nil, nil
	if _, err := s.SaveSettings(ctx, org); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Secret(ctx, "quay"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the org secret quay after a save that keeps none: %v", err)
	}
	got, err := s.RepoSecret(ctx, shop, "quay")
	if err != nil || string(got.Ciphertext) != "c1" {
		t.Fatalf("shop's quay after the org save: %q, %v", got.Ciphertext, err)
	}
	if _, err := s.RepoSecret(ctx, other, "quay"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another repository's quay: %v", err)
	}
}

func TestSettingAndRemovingARepoSecretSavesAVersionWithTheSameText(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "secrets: {}\n")
	if v := writeSecret(t, s, domain.RepoSecretWrite{Repo: shop, Base: 1, Text: "secrets: {}\n", Name: "quay", Sealed: repoSecret("quay", "c1")}); v.N != 2 || v.Text != "secrets: {}\n" || v.Note != "set quay" {
		t.Fatalf("version after set: %+v", v)
	}
	if got, err := s.RepoSecrets(ctx, shop); err != nil || len(got) != 1 || got[0].Name != "quay" || !got[0].StoredAt.Equal(specAt) {
		t.Fatalf("stored secrets %+v, %v", got, err)
	}
	writeSecret(t, s, domain.RepoSecretWrite{Repo: shop, Base: 2, Text: "secrets: {}\n", Name: "quay", Sealed: nil})
	if got, err := s.RepoSecrets(ctx, shop); err != nil || len(got) != 0 {
		t.Fatalf("stored secrets after remove %+v, %v", got, err)
	}
	_, err := s.WriteRepoSecret(ctx, domain.RepoSecretWrite{Repo: shop, Base: 1, Text: "secrets: {}\n", Name: "quay", Sealed: repoSecret("quay", "c2"), By: "mia", At: specAt})
	if !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a secret write on an older base: %v", err)
	}
}

func TestARepoSpecSaveDropsTheValuesOfSecretsItNoLongerNames(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "a\n")
	writeSecret(t, s, domain.RepoSecretWrite{Repo: shop, Base: 1, Text: "a\n", Name: "quay", Sealed: repoSecret("quay", "c1")})
	writeSecret(t, s, domain.RepoSecretWrite{Repo: shop, Base: 2, Text: "a\n", Name: "npm", Sealed: repoSecret("npm", "c2")})
	if _, err := s.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: shop, Base: 3, Text: "b\n", By: "mia", At: specAt, Keep: []string{"npm"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.RepoSecrets(ctx, shop)
	if err != nil || len(got) != 1 || got[0].Name != "npm" {
		t.Fatalf("stored secrets after dropping quay: %+v, %v", got, err)
	}
}
