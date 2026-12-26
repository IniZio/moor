package yamlfile_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func promptsText(forge string) string {
	return "setup: make setup\nprompts:\n  permissions:\n    forge:\n" + forge
}

func TestPromptsPermissionsReadsAndNamesOnlyDot(t *testing.T) {
	here := func(actions ...domain.ForgeAction) domain.ForgeGrant {
		return domain.ForgeGrant{Here: true, Actions: actions}
	}
	cases := map[string]struct {
		text string
		want []domain.ForgeGrant
	}{
		"read and push":      {promptsText("      \".\": [read, push]\n"), []domain.ForgeGrant{here(domain.ForgeRead, domain.ForgePush)}},
		"an empty list":      {promptsText("      \".\": []\n"), []domain.ForgeGrant{here()}},
		"an empty map":       {promptsText("      {}\n"), nil},
		"no forge key":       {"prompts:\n  permissions: {}\n", nil},
		"no prompts at all":  {"setup: make setup\n", nil},
		"a null forge":       {promptsText("      ~\n"), nil},
		"a push on a branch": {promptsText("      \".\": [read, {push: {branches: [fix]}}]\n"), []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}, Pushes: []domain.PushRule{{Branches: []string{"fix"}}}}}},
	}
	for name, c := range cases {
		s, err := yamlfile.ParseRepoSpec([]byte(c.text))
		if err != nil || !reflect.DeepEqual(s.Prompts.Forge, c.want) {
			t.Errorf("%s: %+v, %v, want the grants %+v", name, s.Prompts.Forge, err, c.want)
		}
	}
}

func TestPromptsPermissionsRefusesWhatIsNotTheStartedRepositoryAtItsLine(t *testing.T) {
	cases := map[string]struct {
		text string
		line int
		want string
	}{
		"another repository": {promptsText("      \".\": [read]\n      github.com/example-org/docs-site: [read]\n"), 6, "prompts.permissions.forge may name only \".\", the repository a prompt starts on."},
		"a repository alone": {promptsText("      example-org/shop-web: [read]\n"), 5, "prompts.permissions.forge may name only \".\", the repository a prompt starts on."},
		"push_default":       {"prompts:\n  permissions:\n    forge:\n      \".\": [push]\n    push_default:\n      \".\": [docs/**]\n", 5, "unknown key \"push_default\""},
		"hosts":              {"prompts:\n  permissions:\n    hosts: [a.example.com]\n", 3, "unknown key \"hosts\""},
		"an unknown action":  {promptsText("      \".\": [deploy]\n"), 5, "deploy"},
		"a list":             {promptsText("      [read]\n"), 5, "prompts.permissions.forge is a map"},
		"another key":        {"prompts:\n  tasks: []\n", 2, "unknown key \"tasks\""},
		"prompts as text":    {"prompts: read\n", 1, "prompts must be a mapping"},
		"permissions a list": {"prompts:\n  permissions: [forge]\n", 2, "prompts.permissions must be a mapping"},
	}
	for name, c := range cases {
		_, err := yamlfile.ParseRepoSpec([]byte(c.text))
		var errs yamlfile.ParseErrors
		if !errors.As(err, &errs) || len(errs) != 1 || errs[0].Line != c.line || !strings.Contains(errs[0].Msg, c.want) {
			t.Errorf("%s: %v, want one problem at line %d holding %q", name, err, c.line, c.want)
		}
	}
}
