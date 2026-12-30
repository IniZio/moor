package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestEachStoredSecretKeepsWhoSetItAndWhen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	later := specAt.Add(time.Hour)
	sealed := func(key string, at time.Time) domain.SealedSecret {
		return domain.SealedSecret{Key: key, Ciphertext: []byte("c"), KeyID: "k1", UpdatedAt: at}
	}
	first := domain.SettingsWrite{Base: 0, Text: "a", By: "mia", At: specAt, Secrets: []domain.SealedSecret{sealed("grok/value", specAt)}}
	if _, err := s.SaveSettings(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOrgSecret(ctx, sealed("github/private_key", later), "ken"); err != nil {
		t.Fatal(err)
	}
	want := []domain.SecretChip{{Name: "github/private_key", SetBy: "ken", SetAt: later}, {Name: "grok/value", SetBy: "mia", SetAt: specAt}}
	if got, err := s.OrgSecrets(ctx); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("org secrets %+v, %v, want %+v", got, err, want)
	}
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "secrets: {}\n")
	setRepoSecret(t, s, shop, "quay", "c1")
	got, err := s.RepoSecrets(ctx, domain.RepoSettings(shop))
	if err != nil || len(got) != 1 || got[0].Name != "quay" || got[0].SetBy != "mia" {
		t.Fatalf("shop's secrets %+v, %v, want quay set by mia", got, err)
	}
}
