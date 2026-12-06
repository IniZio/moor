package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

const stateDoc = `# the org's keys
credentials:
  grok:
    value: not set # typed later
  github:
    github_app: {app_id: 7, private_key: set}
`

func TestSettingASecretStateKeepsTheRestOfTheDocument(t *testing.T) {
	out, err := yamlfile.SetSecretState([]byte(stateDoc), "grok/value", domain.SecretSet)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); !strings.Contains(got, "# the org's keys") || !strings.Contains(got, "value: set\n") || !strings.Contains(got, "private_key: set") {
		t.Fatalf("document after the set:\n%s", got)
	}
	out, err = yamlfile.SetSecretState(out, "grok/value", domain.SecretNotSet)
	if err != nil || !strings.Contains(string(out), "value: not set") {
		t.Fatalf("document after the removal: %s, %v", out, err)
	}
}

func TestAGitHubAppWithNoWebhookSecretGetsOne(t *testing.T) {
	out, err := yamlfile.SetSecretState([]byte(stateDoc), "github/webhook_secret", domain.SecretSet)
	if err != nil || !strings.Contains(string(out), "webhook_secret: set") {
		t.Fatalf("document: %s, %v", out, err)
	}
	doc, _, err := yamlfile.ParseSettings(out)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := doc.Settings().GitHubApp(); c.App.WebhookSecret != domain.SecretSet {
		t.Errorf("webhook_secret reads back as %q", c.App.WebhookSecret)
	}
}

func TestASecretTheSettingsDoNotNameIsRefused(t *testing.T) {
	for _, key := range []string{"airwallex/value", "grok/private_key", "github/value", "github/api_url"} {
		if _, err := yamlfile.SetSecretState([]byte(stateDoc), key, domain.SecretSet); err == nil {
			t.Errorf("%s: no error", key)
		}
	}
}
