package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// editsDoc is a saved task as the portal writes it, with comments and a block scalar.
const editsDoc = `# Weekly dependency check
name: dep-check
on:
  workflow_dispatch:
  schedule:
    - cron: 0 9 * * 1 # mondays
prompt: |
  Check the dependencies.
  Report what is old.
# what the run may reach
permissions:
  hosts:
    - a.example.com
harness: claude
`

func set(key, val string) domain.SpecEdit { return domain.SpecEdit{Key: key, Value: val} }

func remove(key string) domain.SpecEdit { return domain.SpecEdit{Key: key, Remove: true} }

func TestApplyEditsChangesOnlyTheKeysEditedAndKeepsEveryOtherLineAndComment(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edits []domain.SpecEdit
		from  string
		want  string
	}{
		"a scalar": {[]domain.SpecEdit{set("harness", "grok")}, editsDoc, strings.Replace(editsDoc, "harness: claude", "harness: grok", 1)},
		"a block scalar prompt": {
			[]domain.SpecEdit{set("prompt", "|\n  Check the dependencies.\n  Report what is old and what is unsafe.\n")},
			editsDoc,
			strings.Replace(editsDoc, "  Report what is old.\n", "  Report what is old and what is unsafe.\n", 1),
		},
		"a nested key": {
			[]domain.SpecEdit{set("permissions.hosts", "[a.example.com, b.example.com]")},
			editsDoc,
			strings.Replace(editsDoc, "  hosts:\n    - a.example.com\n", "  hosts: [a.example.com, b.example.com]\n", 1),
		},
		"a new key": {[]domain.SpecEdit{set("setup", "make setup")}, editsDoc, editsDoc + "setup: make setup\n"},
		"a new key under a missing parent": {
			[]domain.SpecEdit{set("permissions.forge", "{'.': [read]}")}, "name: a\nprompt: Go\n", "name: a\nprompt: Go\npermissions:\n  forge: {'.': [read]}\n",
		},
		"a removed key": {[]domain.SpecEdit{remove("harness")}, editsDoc, strings.Replace(editsDoc, "harness: claude\n", "", 1)},
		"a removed nested key": {
			[]domain.SpecEdit{remove("on.schedule")}, editsDoc, strings.Replace(editsDoc, "  schedule:\n    - cron: 0 9 * * 1 # mondays\n", "", 1),
		},
		"a key that is not there to remove": {[]domain.SpecEdit{remove("setup"), remove("on.pull_request.x")}, editsDoc, editsDoc},
		"edits in order":                    {[]domain.SpecEdit{set("harness", "grok"), remove("harness"), set("setup", "make")}, editsDoc, strings.Replace(editsDoc, "harness: claude\n", "", 1) + "setup: make\n"},
		"a document with no keys":           {[]domain.SpecEdit{set("hosts", "[a.example.com]")}, "", "hosts: [a.example.com]\n"},
	} {
		got, err := yamlfile.ApplyEdits([]byte(c.from), c.edits)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, c.want)
		}
	}
}

func TestApplyEditsRefusesAnEditItCannotApplyNamingItsKey(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit domain.SpecEdit
		says string
	}{
		"a path through a scalar":     {set("prompt.first", "x"), `"prompt" is not a mapping`},
		"a path through a list":       {set("permissions.hosts.0", "x"), `"permissions.hosts" is not a mapping`},
		"a value that is not YAML":    {set("permissions.hosts", "[a.example.com"), `edit "permissions.hosts"`},
		"a key with an empty segment": {set("on..schedule", "x"), `"on..schedule"`},
		"no key":                      {set("", "x"), "edit \"\""},
		"a value and remove":          {domain.SpecEdit{Key: "harness", Value: "grok", Remove: true}, `edit "harness" gives a value and remove`},
		"neither a value nor remove":  {domain.SpecEdit{Key: "harness"}, `edit "harness" gives neither`},
		"a value of only a comment":   {set("harness", "# nothing"), `edit "harness" gives neither`},
	} {
		got, err := yamlfile.ApplyEdits([]byte(editsDoc), []domain.SpecEdit{c.edit})
		if err == nil || !errors.Is(err, yamlfile.ErrInvalid) || !strings.Contains(err.Error(), c.says) || got != nil {
			t.Errorf("%s: got %q, error %v, want it to say %q", name, got, err, c.says)
		}
	}
}

func TestApplyEditsRefusesADocumentThatIsNotAMapping(t *testing.T) {
	t.Parallel()
	if _, err := yamlfile.ApplyEdits([]byte("- a\n- b\n"), []domain.SpecEdit{set("harness", "grok")}); !errors.Is(err, yamlfile.ErrInvalid) {
		t.Errorf("error %v, want invalid", err)
	}
}

// savedSweep is a saved task in the shape of the live CVE sweep: a leading comment, blank lines between keys, a
// commented hosts list and long block scalars with blank lines inside.
const savedSweep = `# Daily, 09:30 Hong Kong time.

name: CVE sweep
repositories:
  - github.com/IniZio/moor-pilot-example
  - github.com/oursky/handbook-review
  - github.com/oursky/eoniq
  - github.com/oursky/wilson-parking
  - github.com/oursky/hkfc
  - github.com/oursky/swire-pmp-data-assistant
  - inizio/moor

on:
  schedule:
    - cron: "30 9 * * *"
      timezone: Asia/Hong_Kong
  workflow_dispatch:
concurrency:
  cancel-in-progress: true

permissions:
  forge:
    ".": [read]
  # Advisory sources this sweep reads. The OSV batch query is a POST.
  hosts:
    - api.osv.dev: ["GET|POST /**"]
    - access.redhat.com
    - cveawg.mitre.org
    - www.cisa.gov
    - api.first.org
    - security-tracker.debian.org
notify: [slack]
results:
  Fix: fail
  Check: look

prompt: |
  Check the critical and high advisories of the last three days against
  this repository with the team's skill, and say which ones affect it.

  Run /engineering-check-cve --days=3 with your skill tool, on the tip of
  the default branch. This task changes nothing and opens no pull request:
  the weekly dependency audit makes the upgrades.

  Nobody answers questions here. Where the skill asks, take its safe
  default and go on. The checkout is the remote's tip, so a stale-branch
  warning is no reason to stop.

  First do the whole check and save the skill's report in the file
  report.md, as the skill printed it: every step of the skill, every
  advisory with its verdict and evidence, the base images and the
  packages inside them, every source and what could not be checked. The
  short page below is no reason for a shorter check or a shorter report.

  Only then write the page from report.md, for a reader with one minute:
  - One table, columns Case, Where, Risk, Do, Result. One row per action
    a person must take, so advisories fixed by the same upgrade share a
    row. Case is the package, a colon, then its advisory ids in order, or
    the first id and "+13" when there are many: "vite: CVE-2026-140097".
    Write it the same way every day. Where is the installed version, the
    component and why it is reachable, in under 15 words. Do is one
    command or one version bump.
  - Result is Fix for what the report calls affected or potentially
    affected with risk medium or higher. Result is Check for what it
    calls uncertain with risk if affected high or critical, and Do is
    then the one command or question that settles it.
  - Everything else gets no row: not affected, present but not
    exploitable, low risk, uncertain below high. Under the table, one
    sentence counts them and names any source that failed.
  - With no row, the page is that one sentence and no table.
  No method, no source list, no pre-check notes on the page.

  The verdict line starts with "act:" and names each row's Do when there
  are rows, and with "nothing to do:" and the count checked when there
  are none.

review: |
  Check report.md against the skill, then the page against report.md.
  Fix what fails:
  - report.md is the skill's report as it printed it, not retold. Every
    advisory row has a verdict and the evidence. Base images and the
    packages inside them were checked, or it says why not.
  - Every source that failed is named, and nothing reads not affected on
    a source that failed.
  - Every affected or potentially affected advisory of risk medium or
    higher, and every uncertain one of risk high or critical, is in a
    page row. No row for anything else.
  - Each Do is a command or version a person can run as written.
  - The verdict line agrees with the rows.
`

func TestApplyEditsRewritesOnlyTheEditedKeysLinesOfASavedTaskAndKeepsEveryOtherByte(t *testing.T) {
	t.Parallel()
	hosts := "  hosts:\n    - api.osv.dev: [\"GET|POST /**\"]\n    - access.redhat.com\n    - cveawg.mitre.org\n    - www.cisa.gov\n    - api.first.org\n    - security-tracker.debian.org\n"
	prompt := savedSweep[strings.Index(savedSweep, "prompt: |\n") : strings.Index(savedSweep, "\n\nreview: |")+1]
	for name, c := range map[string]struct {
		edits    []domain.SpecEdit
		old, new string
	}{
		"a flow list":         {[]domain.SpecEdit{set("notify", "[]")}, "notify: [slack]\n", "notify: []\n"},
		"a nested block list": {[]domain.SpecEdit{set("permissions.hosts", "[api.osv.dev]")}, hosts, "  hosts: [api.osv.dev]\n"},
		"the prompt":          {[]domain.SpecEdit{set("prompt", "|\n  Check.\n\n  Then say.\n")}, prompt, "prompt: |\n  Check.\n\n  Then say.\n"},
		"a removed nested key": {
			[]domain.SpecEdit{remove("on.schedule")}, "  schedule:\n    - cron: \"30 9 * * *\"\n      timezone: Asia/Hong_Kong\n", "",
		},
		"a new nested key": {
			[]domain.SpecEdit{set("concurrency.group", "sweep")}, "  cancel-in-progress: true\n", "  cancel-in-progress: true\n  group: sweep\n",
		},
		"a new key": {[]domain.SpecEdit{set("harness", "grok")}, "  - The verdict line agrees with the rows.\n", "  - The verdict line agrees with the rows.\nharness: grok\n"},
	} {
		got, err := yamlfile.ApplyEdits([]byte(savedSweep), c.edits)
		if want := strings.Replace(savedSweep, c.old, c.new, 1); err != nil || string(got) != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, want)
		}
	}
}

func TestEditRepoSpecDropsAStoredSecretKeyAsAllowRepoHostDoesAndWritesNoOtherSecret(t *testing.T) {
	t.Parallel()
	stored := "hosts:\n  - a.example.com\nsecrets:\n  quay:\n    hosts: [quay.io]\n    # Sealed in the portal.\n    secret: stored\n    send: {basic_user: u}\n    allow: [\"GET /**\"]\n"
	host, err := domain.ParseHostPort("a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := yamlfile.AllowRepoHost([]byte(stored), host, "*")
	if err != nil {
		t.Fatal(err)
	}
	edited, err := yamlfile.EditRepoSpec([]byte(stored), []domain.SpecEdit{set("setup", "make setup")})
	if err != nil || string(edited) != string(allowed)+"setup: make setup\n" || strings.Contains(string(edited), "secret:") {
		t.Errorf("edited %v\n%s\nwant what AllowRepoHost gives\n%s\nand the new key", err, edited, allowed)
	}
	if _, err := yamlfile.ParseRepoSpec(edited); err != nil {
		t.Errorf("the edited spec does not save: %v", err)
	}
	written, err := yamlfile.EditRepoSpec([]byte(stored), []domain.SpecEdit{set("secrets.quay.secret", "hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := yamlfile.ParseRepoSpec(written); err == nil || !strings.Contains(err.Error(), yamlfile.SecretRefusal) || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("a spec an edit wrote a secret into reads %v, want the secret refusal without the value", err)
	}
}
