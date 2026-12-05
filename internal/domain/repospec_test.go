package domain_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func quaySpec() domain.RepoSpec {
	return domain.RepoSpec{Secrets: []domain.Rule{{
		Name: "quay", Credential: "quay", Hosts: []domain.HostPort{{Host: "quay.io", Port: 443}},
		Inject: domain.BasicInject{User: "robot"}, Allow: domain.Access{Any: true},
		BoxEnv: []domain.EnvVar{{Name: "QUAY_TOKEN", Value: domain.PlaceholderText}},
	}}}
}

func TestRepoSpecKeysAreOneForEachFieldOfTheSpec(t *testing.T) {
	if got, want := len(domain.RepoSpecKeys()), reflect.TypeFor[domain.RepoSpec]().NumField(); got != want {
		t.Errorf("%d keys listed for a spec of %d fields: list the key the spec gained or lost", got, want)
	}
}

func TestAStoredRepoSecretIsSetInThePolicyAndOnlyThen(t *testing.T) {
	for stored, want := range map[bool]bool{true: true, false: false} {
		var names []string
		if stored {
			names = []string{"quay"}
		}
		p := domain.Policy{Set: map[string]bool{}}.WithRepoSpec(quaySpec(), 1, names)
		i := slices.IndexFunc(p.Rules, func(r domain.Rule) bool { return r.Covers("quay.io", 443) })
		if i < 0 {
			t.Fatalf("no quay.io rule in %+v", p.Rules)
		}
		if got := p.Gives(p.Rules[i].Credential); got != want {
			t.Errorf("stored %v: Gives %v, want %v", stored, got, want)
		}
	}
}

func TestARepoSecretEnvIsItsPlaceholderInTheBox(t *testing.T) {
	p := domain.Policy{Set: map[string]bool{}}.WithRepoSpec(quaySpec(), 1, []string{"quay"})
	repo := domain.Repo{Host: "github.com", Path: "oursky/shop"}
	i := slices.IndexFunc(p.Rules, func(r domain.Rule) bool { return r.Covers("quay.io", 443) })
	want := domain.EnvVar{Name: "QUAY_TOKEN", Value: p.Rules[i].Placeholder()}
	if got := p.Env(repo); !slices.Contains(got, want) {
		t.Fatalf("Box env %+v, want %+v", got, want)
	}
}
