package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestABranchPatternThatIsNotABranchNameOrGlobIsRefused(t *testing.T) {
	for _, bad := range []string{
		"", " main", "main ", "a b", "/main", "main/", "a//b", "a/./b", "../b", "a**", "**b", "a/**b/c",
		"feature/[ab]", "a?", "{a,b}", "a\\b", "refs/heads/main", "-", "a:b", "a~1", "a^", "a@{1}", "é",
		strings.Repeat("a", 101),
	} {
		if _, err := domain.ParseBranchPattern(bad); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	for _, ok := range []string{"main", "release/**", "v1.*", "team_a/*-hotfix", "a.b-c_d/e"} {
		if _, err := domain.ParseBranchPattern(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func TestProtectedBranchesAreThePresetUntilTheSettingsSayOtherwise(t *testing.T) {
	preset := domain.PresetBranches()
	if want := []domain.BranchPattern{"main", "master", "develop", "release/**", "production", "staging"}; !slices.Equal(preset, want) {
		t.Fatalf("preset %v", preset)
	}
	absent := domain.Settings{}
	if got := absent.Protected(); !slices.Equal(got, preset) {
		t.Errorf("absent key: %v", got)
	}
	if got := (domain.Settings{ProtectedBranches: []domain.BranchPattern{}}).Protected(); len(got) != 0 {
		t.Errorf("an explicit empty list: %v", got)
	}
	own := []domain.BranchPattern{"live"}
	if got := (domain.Settings{ProtectedBranches: own}).Protected(); !slices.Equal(got, own) {
		t.Errorf("own list: %v", got)
	}
	absent.Protected()[0] = "changed"
	if domain.PresetBranches()[0] != "main" {
		t.Errorf("a caller changed the preset")
	}
}

func TestAPolicyCarriesTheProtectedBranchesOfItsSettings(t *testing.T) {
	repo := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	for name, c := range map[string]struct {
		in   []domain.BranchPattern
		want []domain.BranchPattern
	}{
		"absent": {nil, domain.PresetBranches()},
		"empty":  {[]domain.BranchPattern{}, nil},
		"own":    {[]domain.BranchPattern{"live"}, []domain.BranchPattern{"live"}},
	} {
		p := domain.Settings{ProtectedBranches: c.in}.PolicyFor(domain.BoxProxy, 3, domain.Rule{}, domain.NewReadSet(repo, nil, nil), nil)
		if !slices.Equal(p.ProtectedBranches, c.want) {
			t.Errorf("%s: %v, want %v", name, p.ProtectedBranches, c.want)
		}
	}
}

func TestSettingsWithABadProtectedPatternDoNotValidate(t *testing.T) {
	err := domain.Settings{ProtectedBranches: []domain.BranchPattern{"main", "a b"}}.Validate()
	if !errors.Is(err, domain.ErrBadSettings) {
		t.Fatalf("err = %v", err)
	}
}
