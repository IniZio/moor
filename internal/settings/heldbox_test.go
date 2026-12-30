package settings_test

import (
	"context"
	"testing"
)

// A held Box has no repository and no task, so none of the organisation's Box rules reach it: the portal alone.
func TestAHeldBoxGetsNoneOfTheOrganisationsRules(t *testing.T) {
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
	if len(names) != 0 || len(p.Set) != 0 || len(p.Presets) != 0 || p.Repo.Complete() {
		t.Fatalf("rules %v, set %v, presets %v, repository %v, want none of them", names, p.Set, p.Presets, p.Repo)
	}
}
