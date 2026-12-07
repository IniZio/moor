package yamlfile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

const settingsFormDoc = `# Owned by the platform team.
harness: claude # kept as typed
experiments:
  launcher:
    field: harness
    arms: {claude: 50, grok: 50}
rules:
  npm:
    # Reads only.
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
`

func readBack(t *testing.T, text string) string {
	t.Helper()
	doc, err := yamlfile.ParseSettings([]byte(text))
	if err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	return doc.Settings().Harness
}

func TestTheGeneralFormChangesTheAgentAndKeepsEverythingElse(t *testing.T) {
	t.Parallel()
	out, err := yamlfile.ApplyGeneralForm([]byte(settingsFormDoc), "grok")
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{"# Owned by the platform team.", "harness: grok # kept as typed", "arms: {claude: 50, grok: 50}", "# Reads only.", `allow: ["GET /**"]`} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if agent := readBack(t, got); agent != "grok" {
		t.Fatalf("agent read back %q:\n%s", agent, got)
	}
}

func TestTheGeneralFormWithNoChangeGivesTheDocumentBackAsTyped(t *testing.T) {
	t.Parallel()
	bare := "rules:\n  npm:\n    hosts: [registry.npmjs.org]\n    allow: \"*\"\n"
	for _, doc := range []string{settingsFormDoc, bare, ""} {
		out, err := yamlfile.ApplyGeneralForm([]byte(doc), "claude")
		if err != nil || string(out) != doc {
			t.Fatalf("changed %q: %v\n%s", doc, err, out)
		}
	}
}

const networkDoc = `# Owned by the platform team.
protected_branches: [main, develop] # ours
preset_hosts: [npm]
rules:
  npm:
    # Reads only.
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
  github-api:
    hosts: [api.github.com]
    credential: github
    inject: {header: Authorization, form: "token {secret}"}
    allow: ["GET /repos/{repo}/**"]
`

func network(t *testing.T, text string, f domain.NetworkForm) (string, domain.Settings) {
	t.Helper()
	out, err := yamlfile.ApplyNetworkForm([]byte(text), f)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := yamlfile.ParseSettings(out)
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	return string(out), doc.Settings()
}

func TestTheNetworkFormWritesBranchesPresetAndHostsAndKeepsOtherRulesAsTyped(t *testing.T) {
	t.Parallel()
	host, _ := domain.ParseHostPort("api.example.com")
	got, s := network(t, networkDoc, domain.NetworkForm{
		Branches: []domain.BranchPattern{"main", "develop", "hotfix/**"}, Preset: domain.PresetAll, Remove: []string{"npm"},
		Add: &domain.HostRule{Host: host, Credential: "stripe", Methods: []domain.Method{"GET", "POST"}},
	})
	for _, want := range []string{"# Owned by the platform team.", "# ours", `form: "token {secret}"`, `"GET /repos/{repo}/**"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if len(s.ProtectedBranches) != 3 || s.PresetHosts != nil || len(s.Rules) != 2 || strings.Contains(got, "registry.npmjs.org") {
		t.Fatalf("read back %+v:\n%s", s, got)
	}
	added := s.Rules[1]
	if added.Name != "api.example.com" || added.Credential != "stripe" || !added.IsRow() || !slices.Equal(added.Allow.Methods(), []domain.Method{"GET", "POST"}) {
		t.Fatalf("added %+v:\n%s", added, got)
	}
	if s.Rules[0].IsRow() {
		t.Fatalf("a rule with paths reads as a row: %+v", s.Rules[0])
	}
}

func TestTheNetworkFormWithNoChangeGivesTheDocumentBackAsTyped(t *testing.T) {
	t.Parallel()
	same := domain.NetworkForm{Branches: []domain.BranchPattern{"main", "develop"}}
	bare := "rules:\n  npm:\n    hosts: [registry.npmjs.org]\n    allow: \"*\"\n"
	for doc, f := range map[string]domain.NetworkForm{networkDoc: same, bare: {Branches: domain.PresetBranches()}, "": {Branches: domain.PresetBranches()}} {
		out, err := yamlfile.ApplyNetworkForm([]byte(doc), f)
		if err != nil || string(out) != doc {
			t.Fatalf("changed %q: %v\n%s", doc, err, out)
		}
	}
}

func TestTheNetworkFormWritesNoneAsEmptyListsAndAHostWithNoKeyForAnyRequest(t *testing.T) {
	t.Parallel()
	host, _ := domain.ParseHostPort("registry.npmjs.org:8443")
	got, s := network(t, "", domain.NetworkForm{Preset: domain.PresetNone, Add: &domain.HostRule{Host: host}})
	if s.ProtectedBranches == nil || len(s.ProtectedBranches) != 0 || s.PresetHosts == nil || len(s.PresetHosts) != 0 {
		t.Fatalf("read back %+v:\n%s", s, got)
	}
	if len(s.Rules) != 1 || s.Rules[0].Name != "registry.npmjs.org-8443" || !s.Rules[0].Allow.Any || s.Rules[0].Credential != "" {
		t.Fatalf("rules %+v:\n%s", s.Rules, got)
	}
	again, s := network(t, got, domain.NetworkForm{Add: &domain.HostRule{Host: host}})
	if len(s.Rules) != 2 || s.Rules[1].Name != "registry.npmjs.org-8443-2" {
		t.Fatalf("a second rule for the host:\n%s", again)
	}
}
