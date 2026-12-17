package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

const formDoc = `# Owned by the platform team.
name: Dependency check
repositories: [example-org/shop-web]
on:
  workflow_dispatch:
review: Check the table has a row per package. # kept as typed
permissions:
  forge:
    ".": [read]
  hosts:
    - api.osv.dev: ["POST /v1/query"]
prompt: |
  List the outdated dependencies.
`

func formOf(t *testing.T, text string) domain.SpecForm {
	t.Helper()
	spec, err := yamlfile.ParseTaskSpec([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	f, why := domain.FormOf(spec)
	if why != "" {
		t.Fatal(why)
	}
	return f
}

func applied(t *testing.T, text string, f domain.SpecForm) string {
	t.Helper()
	out, err := yamlfile.ApplySpecForm([]byte(text), "dependency-check", f)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestTheFormChangesItsFieldAndKeepsCommentsAndKeysItDoesNotShow(t *testing.T) {
	t.Parallel()
	f := formOf(t, formDoc)
	f.Prompt = "List the outdated dependencies and upgrade them.\n"
	got := applied(t, formDoc, f)
	for _, want := range []string{"# Owned by the platform team.", "review: Check the table has a row per package. # kept as typed", "upgrade them", "POST /v1/query"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if back := formOf(t, got); back.Prompt != f.Prompt {
		t.Fatalf("prompt read back %q", back.Prompt)
	}
}

func TestAFormWithNoChangeGivesTheDocumentBackAsTyped(t *testing.T) {
	t.Parallel()
	bare := "name: Bare\non: {workflow_dispatch: }\nprompt: Check it.\n"
	for _, doc := range []string{formDoc, bare} {
		if got := applied(t, doc, formOf(t, doc)); got != doc {
			t.Fatalf("changed:\n%s", got)
		}
	}
}

func TestTheFormWritesTriggersRepositoriesAccessAndHosts(t *testing.T) {
	t.Parallel()
	f := formOf(t, formDoc)
	f.ByHand, f.PullRequest = false, true
	f.Schedule = &domain.ScheduleOn{Cron: "0 9 * * 1", Timezone: "Asia/Hong_Kong"}
	api, _ := domain.ParseRepo("example-org/shop-api")
	f.Repositories = append(f.Repositories, api)
	f.Access = []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	npm, _ := domain.ParseHostPort("registry.npmjs.org")
	f.Hosts = append(f.Hosts, npm)
	got := applied(t, formDoc, f)
	back := formOf(t, got)
	if back.ByHand || !back.PullRequest || back.Schedule == nil || *back.Schedule != *f.Schedule {
		t.Fatalf("triggers read back %+v:\n%s", back, got)
	}
	if len(back.Repositories) != 2 || len(back.Access) != 2 || len(back.Hosts) != 2 || !strings.Contains(got, "POST /v1/query") {
		t.Fatalf("lists read back %+v:\n%s", back, got)
	}
	f.Schedule, f.Hosts, f.Access, f.Repositories = nil, nil, nil, nil
	got = applied(t, got, f)
	for _, gone := range []string{"schedule", "permissions", "repositories"} {
		if strings.Contains(got, gone) {
			t.Fatalf("kept %s:\n%s", gone, got)
		}
	}
}

func TestAnEmptyDocumentGetsTheSlugAsItsName(t *testing.T) {
	t.Parallel()
	got := applied(t, "", domain.SpecForm{Prompt: "Check it.", ByHand: true})
	if back := formOf(t, got); back.Prompt != "Check it." || !back.ByHand || !strings.Contains(got, "name: dependency-check") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestAFormOnNoDocumentMakesASavedTaskThatReadsBack(t *testing.T) {
	t.Parallel()
	repo := []domain.Repo{{Host: domain.DefaultRepoHost, Path: "example-org/shop-web"}}
	for name, tc := range map[string]struct {
		form domain.SpecForm
		want func(t *testing.T, s domain.TaskSpec)
	}{
		"by hand": {
			domain.SpecForm{Prompt: "Look around.", ByHand: true, Repositories: repo, Harness: "grok", Access: []domain.ForgeAction{domain.ForgeRead}},
			func(t *testing.T, s domain.TaskSpec) {
				if s.On.WorkflowDispatch == nil || s.Harness != "grok" || len(s.Forge) != 1 {
					t.Errorf("read back %+v", s)
				}
			},
		},
		"pull requests": {
			domain.SpecForm{Prompt: "Review it.", PullRequest: true, Repositories: repo},
			func(t *testing.T, s domain.TaskSpec) {
				if s.On.PullRequest == nil || s.Harness != "" {
					t.Errorf("read back %+v", s)
				}
			},
		},
		"schedule": {
			domain.SpecForm{Prompt: "Check.", Repositories: repo, Schedule: &domain.ScheduleOn{Cron: "0 9 * * 1-5", Timezone: "Asia/Hong_Kong"}},
			func(t *testing.T, s domain.TaskSpec) {
				if len(s.On.Schedule) != 1 || s.On.Schedule[0].Timezone != "Asia/Hong_Kong" || len(s.Repositories) != 1 {
					t.Errorf("read back %+v", s)
				}
			},
		},
	} {
		tc.want(t, readSavedTask(t, name, tc.form))
	}
}

// readSavedTask applies form to no document and parses the saved task it makes, which is named for its slug.
func readSavedTask(t *testing.T, name string, form domain.SpecForm) domain.TaskSpec {
	t.Helper()
	got := applied(t, "", form)
	spec, err := yamlfile.ParseTaskSpec([]byte(got))
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, got)
	}
	if spec.Name != "dependency-check" {
		t.Errorf("%s: name %q", name, spec.Name)
	}
	return spec
}

func TestAnEmptyHarnessLeavesTheDocumentsOwnAgentAlone(t *testing.T) {
	t.Parallel()
	doc := formDoc + "harness: grok\n"
	f := formOf(t, doc)
	if got := applied(t, doc, f); got != doc {
		t.Errorf("a form with no harness changed the document:\n%s", got)
	}
}
