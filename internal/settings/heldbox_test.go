package settings_test

import (
	"context"
	"reflect"
	"testing"
)

// A held Box has no repository, so of the organisation's Box rules it gets only those that add no credential.
func TestAHeldBoxGetsTheOrganisationsRulesThatAddNoCredential(t *testing.T) {
	f := newFixture(reversingSealer{})
	ctx := context.Background()
	f.setSecret(t, "stagingkey/value", "s3cr3t")
	f.setSecret(t, "github/private_key", "PEM")
	f.save(t, 0, "app github\n"+
		"gitrule git github.com github\nrule api api.github.com github\nrule staging api.example.com stagingkey\nrule npm registry.npmjs.org -\n")
	p, err := f.svc.HeldPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range p.Rules {
		names = append(names, r.Name)
	}
	if !reflect.DeepEqual(names, []string{"npm"}) || len(p.Set) != 0 || p.Repo.Complete() {
		t.Fatalf("rules %v, set %v, repository %v, want npm alone with no credential and no repository", names, p.Set, p.Repo)
	}
}
