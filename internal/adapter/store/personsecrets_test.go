package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func ownSealed(conn string, at time.Time) domain.SealedSecret {
	return domain.SealedSecret{Key: conn, Ciphertext: []byte("c-" + conn), KeyID: "k1", UpdatedAt: at}
}

func setOwn(t *testing.T, s *Store, person domain.Person, sec domain.SealedSecret) {
	t.Helper()
	if err := s.SetPersonSecret(context.Background(), person, sec); err != nil {
		t.Fatal(err)
	}
}

func TestAPersonsSecretsAreTheirOwnAndNobodyElseLists(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	later := specAt.Add(time.Hour)
	setOwn(t, s, "mia@example.com", ownSealed("anthropic", specAt))
	setOwn(t, s, "mia@example.com", ownSealed("anthropic", later))
	setOwn(t, s, "ken@example.com", ownSealed("grok", specAt))
	want := map[string]time.Time{"anthropic": later}
	if got, err := s.PersonSecrets(ctx, "mia@example.com"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("mia's secrets %v, %v, want %v", got, err, want)
	}
	if got, err := s.PersonSecret(ctx, "ken@example.com", "anthropic"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("ken reads mia's anthropic: %+v, %v", got, err)
	}
	if got, err := s.PersonSecret(ctx, "mia@example.com", "anthropic"); err != nil || string(got.Ciphertext) != "c-anthropic" {
		t.Fatalf("mia's anthropic %+v, %v", got, err)
	}
}

func TestDeletingAPersonsSecretLeavesEveryoneElses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	setOwn(t, s, "mia@example.com", ownSealed("anthropic", specAt))
	setOwn(t, s, "ken@example.com", ownSealed("anthropic", specAt))
	if err := s.DeletePersonSecret(ctx, "ken@example.com", "grok"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("ken deletes a grok key he never stored: %v", err)
	}
	if err := s.DeletePersonSecret(ctx, "mia@example.com", "anthropic"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PersonSecrets(ctx, "mia@example.com"); err != nil || len(got) != 0 {
		t.Fatalf("mia's secrets after delete %v, %v", got, err)
	}
	if got, err := s.PersonSecrets(ctx, "ken@example.com"); err != nil || len(got) != 1 {
		t.Fatalf("ken's secrets %v, %v", got, err)
	}
}

func TestRewritingPeopleMovesTheirSecrets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	setOwn(t, s, "mia", ownSealed("anthropic", specAt))
	counts, err := s.RewritePeople(ctx, func(p domain.Person) (domain.Person, error) {
		if p == "mia" {
			return "mia@example.com", nil
		}
		return p, nil
	})
	if err != nil || counts["person_secrets.person"] != 1 {
		t.Fatalf("rewrite %v, %v", counts, err)
	}
	if got, err := s.PersonSecrets(ctx, "mia@example.com"); err != nil || len(got) != 1 {
		t.Fatalf("mia@example.com's secrets %v, %v", got, err)
	}
}

func TestRewritingPeopleOntoOneWhoHoldsTheSameKeyKeepsTheirsAndDropsTheOld(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	later := specAt.Add(time.Hour)
	setOwn(t, s, "mia@example.com,1001", ownSealed("anthropic", specAt))
	setOwn(t, s, "mia@example.com,1001", ownSealed("grok", specAt))
	setOwn(t, s, "mia@example.com", ownSealed("anthropic", later))
	_, err := s.RewritePeople(ctx, func(p domain.Person) (domain.Person, error) { return p.EmailCutover(), nil })
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{"anthropic": later, "grok": specAt}
	if got, err := s.PersonSecrets(ctx, "mia@example.com"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("mia's secrets %v, %v, want %v", got, err, want)
	}
	if got, err := s.PersonSecrets(ctx, "mia@example.com,1001"); err != nil || len(got) != 0 {
		t.Fatalf("the old key keeps %v, %v", got, err)
	}
}
