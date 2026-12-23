package yamlfile_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

var exampleSettings = func() []byte {
	b, err := os.ReadFile("testdata/example-settings.yaml")
	if err != nil {
		panic(err)
	}
	return b
}()

func TestParseSettingsExample(t *testing.T) {
	doc, err := yamlfile.ParseSettings(exampleSettings)
	if err != nil {
		t.Fatal(err)
	}
	s := doc.Settings()
	app, ok := s.GitHubApp()
	if !ok || app.Name != "github" || *app.App != (domain.GitHubApp{AppID: 12345}) {
		t.Fatalf("github app %+v", app)
	}
	names := make([]string, len(s.Rules))
	for i, r := range s.Rules {
		names[i] = r.Name
	}
	if want := []string{"npm", "anthropic", "github-api", "github-git", "staging-api", "staging-db"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("rules %v, want %v", names, want)
	}
	gh := s.Rules[2]
	wantGH := domain.Rule{
		Name: "github-api", Hosts: []domain.HostPort{{Host: "api.github.com", Port: 443}}, Credential: "github",
		Inject: domain.HeaderInject{Name: "Authorization", Form: "token {secret}"},
		Allow: domain.Access{Entries: []domain.Entry{
			{Methods: []domain.Method{"GET"}, Path: "/repos/{repo}/**"},
			{Methods: []domain.Method{"GET", "POST"}, Path: "/repos/{repo}/pulls"},
			{Methods: []domain.Method{"POST"}, Path: "/graphql"},
		}},
		Ask:           []domain.Entry{{Methods: []domain.Method{"DELETE"}, Path: "/repos/{repo}/**"}},
		BoxEnv:        []domain.EnvVar{{Name: "GH_TOKEN", Value: "placeholder"}, {Name: "GH_REPO", Value: "{repo}"}},
		GraphQLListed: true,
	}
	gh.GraphQLMutations = nil
	if !reflect.DeepEqual(gh, wantGH) || len(s.Rules[2].GraphQLMutations) != 11 {
		t.Fatalf("got  %+v\nwant %+v", gh, wantGH)
	}
	if s.Rules[3].Inject != (domain.BasicInject{User: "x-access-token"}) || !s.Rules[5].Allow.Any || s.Rules[5].Hosts[0] != (domain.HostPort{Host: "*.staging.shop.example", Port: 5432}) {
		t.Fatalf("git and db rules %+v %+v", s.Rules[3], s.Rules[5])
	}
}

func TestAnEntryWithNoPathIsReportedAsAProblemAndAHint(t *testing.T) {
	text := "rules:\n  api:\n    hosts: [api.example.com]\n    allow:\n      - PATCH\n"
	_, err := yamlfile.ParseSettings([]byte(text))
	var lines yamlfile.ParseErrors
	if !errors.As(err, &lines) || len(lines) != 1 {
		t.Fatalf("err = %v", err)
	}
	if got := lines[0]; got.Line != 5 || got.Msg != "PATCH names no path" || !strings.Contains(got.Hint, "METHODS /path") {
		t.Errorf("got %+v", got)
	}
}

func TestASecretFieldIsLiftedOnReadAndRefusedOnSave(t *testing.T) {
	cases := []struct{ value, secret string }{
		{"set", ""},
		{"not set", ""},
		{`"not set"`, ""},
		{"sk-live-9f8e7d", "sk-live-9f8e7d"},
		{`"quoted # secret: 1"`, "quoted # secret: 1"},
		{"Set", "Set"},
		{"12345", "12345"},
		{"|\n      line one\n      line two", "line one\nline two\n"},
	}
	for _, c := range cases {
		in := yml("credentials:", "  c:", "    value: "+c.value, "rules:", "  r:", "    hosts: [a.example]", "    credential: c",
			"    inject: {basic_user: x}", "    allow: \"*\"")
		assertLifted(t, in, c.value, c.secret)
		assertRefused(t, in, c.value, c.secret)
	}
}

// assertLifted reads in, whose credential c holds value, and wants secret lifted out and no credential entry left.
func assertLifted(t *testing.T, in []byte, value, secret string) {
	t.Helper()
	doc, err := yamlfile.ReadSettings(in)
	if err != nil {
		t.Errorf("%q: %v", value, err)
		return
	}
	if got := doc.Settings(); len(got.Credentials) != 0 || got.Rules[0].Credential != "c" {
		t.Errorf("%q: settings %+v, want no credential entry and a rule naming c", value, got)
	}
	if want := wantSecret(secret); !reflect.DeepEqual(doc.Secrets(), want) {
		t.Errorf("%q: secrets %v, want %q", value, doc.Secrets(), secret)
	}
	assertRenderHolds(t, doc, secret)
	if out, _ := doc.Render(); strings.Contains(string(out), "value") || strings.Contains(string(out), "credentials") {
		t.Errorf("%q: rendered %q", value, out)
	}
}

// assertRefused saves in and wants one refusal on line 3 that holds no part of secret.
func assertRefused(t *testing.T, in []byte, value, secret string) {
	t.Helper()
	_, err := yamlfile.ParseSettings(in)
	var lines yamlfile.ParseErrors
	if !errors.As(err, &lines) || len(lines) != 1 || lines[0].Line != 3 || lines[0].Msg != yamlfile.SecretRefusal {
		t.Errorf("%q: save %v, want the refusal on line 3", value, err)
		return
	}
	if secret != "" && containsAny(err.Error(), strings.Split(secret, "\n")) {
		t.Errorf("%q: the refusal holds the secret: %v", value, err)
	}
}

func wantSecret(secret string) []domain.NewSecret {
	if secret == "" {
		return nil
	}
	return []domain.NewSecret{{Key: "c/value", Value: secret}}
}

func assertRenderHolds(t *testing.T, doc yamlfile.SettingsDoc, secret string) {
	t.Helper()
	out, err := doc.Render()
	if err != nil || secret != "" && containsAny(string(out), strings.Split(secret, "\n")) {
		t.Errorf("rendered %q, %v", out, err)
	}
}

func containsAny(text string, parts []string) bool {
	for _, p := range parts {
		if p != "" && strings.Contains(text, p) {
			return true
		}
	}
	return false
}

const commented = `# Org settings: keep this file small
rules: # what the Box reaches
  # the model API
  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: "*" # any request
credentials:
  anthropic:
    value: "sk-live-TOPSECRET-1" # sk-live-TOPSECRET-1 is the key
# trailing note
`

func TestSettingsRoundTripNeverLeaksASecret(t *testing.T) {
	doc, err := yamlfile.ReadSettings([]byte(commented))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc.Secrets(), []domain.NewSecret{{Key: "anthropic/value", Value: "sk-live-TOPSECRET-1"}}) {
		t.Fatalf("secrets = %v", doc.Secrets())
	}
	out, err := doc.Render()
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if strings.Contains(text, "TOPSECRET") || strings.Contains(text, "sk-live") {
		t.Fatalf("the secret leaked:\n%s", text)
	}
	assertKept(t, text, "# Org settings: keep this file small", "# what the Box reaches", "# the model API", "# any request",
		"# trailing note", `form: "{secret}"`)
	if strings.Contains(text, "credentials") || strings.Contains(text, "value") {
		t.Errorf("the secret field stayed:\n%s", text)
	}
	assertOrder(t, text, "rules:", "anthropic:", "# trailing note")
	again, err := yamlfile.ParseSettings(out)
	if err != nil || !reflect.DeepEqual(again.Settings(), doc.Settings()) {
		t.Fatalf("round trip: %v", err)
	}
}

func assertOrder(t *testing.T, text string, keys ...string) {
	t.Helper()
	last := -1
	for _, k := range keys {
		at := strings.Index(text, k)
		if at <= last {
			t.Fatalf("key order changed at %q:\n%s", k, text)
		}
		last = at
	}
}

func assertKept(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("render lost %q:\n%s", p, text)
		}
	}
}

func TestSettingsFromTypedValuesRender(t *testing.T) {
	doc, err := yamlfile.ParseSettings(exampleSettings)
	if err != nil {
		t.Fatal(err)
	}
	out, err := yamlfile.RenderSettings(doc.Settings())
	if err != nil {
		t.Fatal(err)
	}
	again, err := yamlfile.ParseSettings(out)
	if err != nil || !reflect.DeepEqual(again.Settings(), doc.Settings()) {
		t.Fatalf("%v:\n%s", err, out)
	}
}

func TestTheOldKeysAreRefusedByName(t *testing.T) {
	_, err := yamlfile.ParseSettings(yml("repositories: []", "allow:", "  - a.example:443 GET", "connections: []"))
	var lines yamlfile.ParseErrors
	if !errors.As(err, &lines) || len(lines) != 2 {
		t.Fatalf("err = %v", err)
	}
	if lines[0].Line != 2 || !strings.Contains(lines[0].Msg, "rules") || lines[1].Line != 4 || !strings.Contains(lines[1].Msg, "credentials") {
		t.Fatalf("errors %+v", lines)
	}
}

func TestEachProblemNamesItsLine(t *testing.T) {
	head := []string{"# org settings", "# for the tests", "# of each line", "rules:", "  r:"}
	cases := []struct {
		name string
		rule []string
		line int
		msg  string
	}{
		{"a bad host", []string{"    hosts: [bad_host]", "    allow: \"*\""}, 6, "host"},
		{"a credential that is no name", []string{"    hosts: [a.example]", "    credential: Other", "    inject: {basic_user: x}", "    allow: \"*\""}, 7, "lower-case"},
		{"credential without inject", []string{"    hosts: [a.example]", "    credential: key", "    allow: \"*\""}, 6, "together"},
		{"a bad entry", []string{"    hosts: [a.example]", "    allow:", "      - GET /x", "      - get /y"}, 9, "method"},
		{"a query in an ask entry", []string{"    hosts: [a.example]", "    allow: \"*\"", "    ask: [\"GET /x?y=1\"]"}, 8, "query"},
		{"allow of another word", []string{"    hosts: [a.example]", "    allow: all"}, 7, "allow"},
		{"a form without the secret", []string{"    hosts: [a.example]", "    credential: key", "    inject: {header: X-Key, form: \"Bearer\"}", "    allow: \"*\""}, 8, "{secret}"},
		{"a placeholder without a credential", []string{"    hosts: [a.example]", "    allow: \"*\"", "    box_env: {TOKEN: placeholder}"}, 8, "placeholder"},
		{"a variable the product sets", []string{"    hosts: [a.example]", "    allow: \"*\"", "    box_env: {HTTPS_PROXY: x}"}, 8, "product sets"},
		{"a variable the harness session holds", []string{"    hosts: [a.example]", "    allow: \"*\"", "    box_env: {TASK_PROMPT: x}"}, 8, "product sets"},
		{"a mutation that is no field name", []string{"    hosts: [a.example]", "    allow: \"*\"", "    graphql_mutations: [\"merge pull\"]"}, 8, "field name"},
		{"an unknown rule key", []string{"    hosts: [a.example]", "    allow: \"*\"", "    deny: [x]"}, 8, "unknown key"},
		{"{allowed} with a static credential", []string{"    hosts: [a.example]", "    credential: key", "    inject: {basic_user: x}", "    allow: [\"GET /{allowed}.git/info/refs\"]"}, 9, "GitHub App"},
		{"{allowed} with no credential", []string{"    hosts: [a.example]", "    allow:", "      - GET /x", "      - GET /{allowed}/x"}, 9, "GitHub App"},
		{"{allowed} in an ask entry with no credential", []string{"    hosts: [a.example]", "    allow: \"*\"", "    ask: [\"DELETE /{allowed}/x\"]"}, 8, "GitHub App"},
		{"{allowed} in box_env", []string{"    hosts: [a.example]", "    allow: \"*\"", "    box_env: {R: \"{allowed}\"}"}, 8, "{allowed}"},
	}
	for _, c := range cases {
		_, err := yamlfile.ParseSettings(yml(append(append([]string{}, head...), c.rule...)...))
		var lines yamlfile.ParseErrors
		if !errors.As(err, &lines) || lines[0].Line != c.line || !strings.Contains(lines[0].Msg, c.msg) {
			t.Errorf("%s: %v, want line %d naming %q", c.name, err, c.line, c.msg)
		}
	}
	app := yml("credentials:", "  github:", "    github_app: {app_id: 7}", "rules:", "  git:", "    hosts: [github.com]", "    credential: github",
		"    inject: {basic_user: x-access-token}", "    allow: [\"GET /{allowed}.git/info/refs\", \"POST /{allowed}.git/git-upload-pack\"]")
	if _, err := yamlfile.ParseSettings(app); err != nil {
		t.Errorf("{allowed} in a GitHub App rule: %v", err)
	}
	_, err := yamlfile.ParseSettings(yml("credentials:", "  github:", "    github_app: {app_id: seven}"))
	var lines yamlfile.ParseErrors
	if !errors.As(err, &lines) || lines[0].Line != 3 || !strings.Contains(lines[0].Msg, "app_id") {
		t.Errorf("a bad app id: %v", err)
	}
}

func TestADocumentThatStillListsRepositoriesLoadsAndRendersWithoutThem(t *testing.T) {
	old := yml("# org settings", "repositories:", "  - example-org/shop-web", "protected_branches: [main]")
	doc, err := yamlfile.ParseSettings(old)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Dropped(), "repositories is no longer used") {
		t.Errorf("dropped %q", doc.Dropped())
	}
	out, err := doc.Render()
	if err != nil || string(out) != "# org settings\nprotected_branches: [main]\n" {
		t.Errorf("rendered %q, %v", out, err)
	}
	if again, err := yamlfile.ParseSettings(out); err != nil || again.Dropped() != "" {
		t.Errorf("the saved text again: %q, %v", again.Dropped(), err)
	}
}

// TestACommentOnASecretFieldOrItsCredentialIsKept reads a stored document whose credentials all go, before and after
// rules, and wants every comment over them kept.
func TestACommentOnASecretFieldOrItsCredentialIsKept(t *testing.T) {
	rules := "rules:\n  shop:\n    hosts: [a.example]\n    credential: shop\n    inject: {basic_user: x}\n    allow: \"*\"\n"
	creds := "credentials:\n  # The shop's staging key.\n  shop:\n    # Rotated each month.\n    value: set\n  checkout:\n    value: not set\n"
	for name, in := range map[string]string{"credentials first": "# Org settings\n" + creds + rules, "credentials last": "# Org settings\n" + rules + creds} {
		doc, err := yamlfile.ReadSettings([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := doc.Render()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := string(out)
		assertKept(t, text, "# Org settings", "# The shop's staging key.", "# Rotated each month.")
		if strings.Contains(text, "credentials") || strings.Contains(text, "value") {
			t.Errorf("%s: a secret field stayed:\n%s", name, text)
		}
		if _, err := yamlfile.ParseSettings(out); err != nil {
			t.Errorf("%s: the rendered document does not save: %v\n%s", name, err, text)
		}
	}
}
