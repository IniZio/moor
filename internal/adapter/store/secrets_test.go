package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestEachStoredSecretKeepsWhoSetItAndWhen(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	later := specAt.Add(time.Hour)
	sealed := func(key string, at time.Time) domain.SealedSecret {
		return domain.SealedSecret{Key: key, Ciphertext: []byte("c"), KeyID: "k1", UpdatedAt: at}
	}
	keep := []string{"github/private_key", "grok/value"}
	first := domain.SettingsWrite{Base: 0, Text: "a", By: "mia", At: specAt, Keep: keep, Secrets: []domain.SealedSecret{sealed("grok/value", specAt)}}
	second := domain.SettingsWrite{Base: 1, Text: "b", By: "ken", At: later, Keep: keep, Secrets: []domain.SealedSecret{sealed("github/private_key", later)}}
	for _, w := range []domain.SettingsWrite{first, second} {
		if _, err := s.SaveSettings(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	want := []domain.SecretChip{{Name: "github/private_key", SetBy: "ken", SetAt: later}, {Name: "grok/value", SetBy: "mia", SetAt: specAt}}
	if got, err := s.OrgSecrets(ctx); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("org secrets %+v, %v, want %+v", got, err, want)
	}
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	saveSpec(t, s, shop, 0, "secrets: {}\n")
	writeSecret(t, s, domain.RepoSecretWrite{Repo: shop, Base: 1, Text: "secrets: {}\n", Name: "quay", Sealed: repoSecret("quay", "c1")})
	got, err := s.RepoSecrets(ctx, shop)
	if err != nil || len(got) != 1 || got[0].Name != "quay" || got[0].SetBy != "mia" {
		t.Fatalf("shop's secrets %+v, %v, want quay set by mia", got, err)
	}
}
