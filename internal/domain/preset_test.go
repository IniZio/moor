package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestEveryPresetGroupMakesRules(t *testing.T) {
	groups := domain.PresetGroups()
	if len(groups) < 25 {
		t.Fatalf("%d groups", len(groups))
	}
	for _, g := range groups {
		if p := (domain.Policy{Presets: []domain.HostGroup{g}}).WithPreset(); len(p.Rules) == 0 {
			t.Errorf("group %s makes no rule", g)
		}
	}
}

func TestEveryPresetRuleAddsNoCredentialAndOnlyPathRowsFilterMethods(t *testing.T) {
	p := domain.Policy{Presets: domain.PresetGroups()}.WithPreset()
	for _, r := range p.Rules {
		if _, err := domain.ParseName(r.Name); err != nil || r.Credential != "" || r.Inject != nil || len(r.Ask) > 0 || r.Allow.Any == (len(r.Allow.Entries) > 0) {
			t.Errorf("rule %+v", r)
		}
		for _, e := range r.Allow.Entries {
			if !slices.Equal(e.Methods, []domain.Method{"GET", "HEAD"}) {
				t.Errorf("rule %s allows %v", r.Name, e.Methods)
			}
		}
	}
}

func TestNoPresetHostTakesAnUploadOrOpensAllOfGitHub(t *testing.T) {
	uploads := []string{"upload.pypi.org", "uploads.github.com", "storage.googleapis.com", "api.github.com", "github.com:22"}
	p := domain.Policy{Presets: domain.PresetGroups()}.WithPreset()
	for _, r := range p.Rules {
		for _, h := range r.Hosts {
			if slices.Contains(uploads, h.String()) {
				t.Errorf("rule %s lists %s", r.Name, h)
			}
			if h.Host == "github.com" && r.Allow.Entries[0].Path == "/**" {
				t.Errorf("rule %s reads all of github.com", r.Name)
			}
		}
	}
}

func TestAPresetPolicyIsNotExpandedTwice(t *testing.T) {
	once := domain.Policy{Presets: domain.PresetGroups()}.WithPreset()
	twice := once.WithPreset()
	if len(once.Rules) == 0 || len(twice.Rules) != len(once.Rules) {
		t.Errorf("%d rules, then %d", len(once.Rules), len(twice.Rules))
	}
}

func TestAWrongPresetGroupIsRefusedInPlainWords(t *testing.T) {
	_, err := domain.ParseHostGroup("npmjs")
	if !errors.Is(err, domain.ErrBadSettings) || !strings.Contains(err.Error(), `preset host group "npmjs" is not one of npm, pypi`) {
		t.Fatalf("%v", err)
	}
	for name, list := range map[string][]domain.HostGroup{"unknown": {"npm", "nope"}, "twice": {"npm", "npm"}} {
		if err := (domain.Settings{PresetHosts: list}).Validate(); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, list := range map[string][]domain.HostGroup{"absent": nil, "off": {}, "some": {"npm", "debian"}} {
		if err := (domain.Settings{PresetHosts: list}).Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
