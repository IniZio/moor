package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func mustRepo(t *testing.T, s string) domain.Repo {
	t.Helper()
	r, err := domain.ParseRepo(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// readingSpec is a saved task that sets every field the reading has a row for.
func readingSpec(t *testing.T) domain.TaskSpec {
	t.Helper()
	osv, err := domain.ParseHostPort("api.osv.dev")
	if err != nil {
		t.Fatal(err)
	}
	get, err := domain.ParseEntry("GET /v1/**")
	if err != nil {
		t.Fatal(err)
	}
	os := mustRepo(t, "example-org/os-agent")
	return domain.TaskSpec{
		Name: "Regression check", Harness: "grok", Model: "large-2",
		Repositories: []domain.Repo{mustRepo(t, "example-org/shop-web")},
		On: domain.On{
			PullRequest:      &domain.PullRequestOn{Repositories: []domain.Repo{mustRepo(t, "example-org/school-web"), mustRepo(t, "example-org/shop-web")}},
			WorkflowDispatch: &domain.DispatchOn{},
		},
		Concurrency: domain.Concurrency{CancelInProgress: true},
		Forge: []domain.ForgeGrant{
			{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}},
			{Repo: os, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}, DefaultPaths: []string{"repos/**/project-map/**"}},
		},
		Hosts:        []domain.HostAllow{{Host: osv, Allow: []domain.Entry{get}}},
		Results:      domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Looks off", Outcome: domain.OutcomeLook}},
		Notify:       []domain.NotifySink{domain.NotifySlack},
		Prompt:       "Check the pull request ${{ event.pull_request.html_url || 'none' }}.\n\nWrite one table.\n",
		ReviewPrompt: "Did every case get a row?",
	}
}

func readingText(r readRow) string {
	var b strings.Builder
	b.WriteString(r.Label + " [" + r.Key + "]")
	for _, l := range r.Lines {
		b.WriteString(" | " + l.Text)
		if l.Note != "" {
			b.WriteString(" (" + l.Note + ")")
		}
	}
	for _, w := range r.Words {
		b.WriteString(" | " + w.Word + "=" + w.Outcome)
	}
	return b.String()
}

func TestASavedTaskReadsBackOneRowPerFieldItSetsInOneOrder(t *testing.T) {
	rows := (&server{}).specReading(readingSpec(t))
	var got []string
	for _, r := range rows {
		got = append(got, readingText(r))
	}
	want := []string{
		"Starts [on] | Pull requests, or by hand | school-web, shop-web",
		"Runs on [repositories] | example-org/shop-web",
		"Agent [harness] | grok | large-2",
		"If a run starts during another [concurrency] | The older run stops",
		"GitHub access [permissions.forge] | Its own repository (read) | example-org/os-agent (read, push)",
		"Hosts it may reach [permissions.hosts] | api.osv.dev (GET, under /v1)",
		"May push to the default branch [permissions.push_default] | example-org/os-agent (only repos/**/project-map/**)",
		"Results [results] | Pass=pass | Looks off=look",
		"Also tells [notify] | Slack",
		"Prompt [prompt] | 2 paragraphs (fills in event.pull_request.html_url)",
		"Self-check [review] | 1 paragraph",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A saved task that declares outputs reads back one line for each, with its type and the columns of a table, and the
// column its check follows, in the aside's words: nothing there says forge, team, spec or harness.
func TestSpecReadingShowsOutputsAndCheck(t *testing.T) {
	spec := domain.TaskSpec{Name: "Regression check", Prompt: "Check it.\n", Outputs: casesDeclared(t)}
	var got []string
	for _, r := range (&server{}).specReading(spec) {
		got = append(got, readingText(r))
		for _, bad := range []string{"forge", "team", "spec", "harness"} {
			if strings.Contains(strings.ToLower(r.Label), bad) {
				t.Errorf("row %q says %q", r.Label, bad)
			}
		}
	}
	want := []string{
		"Outputs [outputs] | report (page) | cases (table: case, evidence, result, reason)",
		"Check [check] | cases · result",
		"Prompt [prompt] | 1 paragraph",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if rows := (&server{}).specReading(domain.TaskSpec{Name: "Plain", Prompt: "Look.\n", Results: domain.ResultWords{{Word: "Ok", Outcome: domain.OutcomePass}}}); len(rows) != 2 || rows[0].Key != "results" {
		t.Errorf("a task that declares nothing reads back %+v, want its results and prompt alone", rows)
	}
}

// A saved task whose check follows a declared column lists that column's words on its own page, not the default words.
func TestASavedTasksPageListsTheWordsOfTheColumnItsCheckFollows(t *testing.T) {
	t.Parallel()
	spec := reviewSpec(t)
	spec.Outputs = casesDeclared(t)
	h, _, _ := formReplica(t, spec)
	w := call(h, http.MethodGet, "/saved/review?tab=prompt", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("the saved task's page: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if i := strings.Index(body, ">Results<"); i < 0 {
		t.Fatalf("the Prompt tab has no Results block:\n%s", body)
	}
	hasAll(t, body, "<span>Pass</span>", "<span>Looks off</span>", "<span>Fail</span>", "<span>Blocked</span>")
	if strings.Contains(body, "<span>Skipped</span>") {
		t.Errorf("the page lists Skipped, a default word the check column does not have")
	}
}

// A task whose outputs are declared but whose check is not has an Outputs row and no Check row.
func TestSpecReadingOfOutputsWithNoCheckHasNoCheckRow(t *testing.T) {
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{{Name: "report", Type: domain.OutputPage}}, "")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var keys []string
	for _, r := range (&server{}).specReading(domain.TaskSpec{Name: "One page", Outputs: d}) {
		keys = append(keys, r.Key+"="+readingText(r))
	}
	if want := "outputs=Outputs [outputs] | report (page)"; strings.Join(keys, ";") != want {
		t.Errorf("rows %v, want %q", keys, want)
	}
}

func TestASavedTaskThatSetsLittleReadsBackOnlyWhatItSets(t *testing.T) {
	spec := domain.TaskSpec{Name: "Quiet", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "Look around."}
	var keys []string
	for _, r := range (&server{}).specReading(spec) {
		keys = append(keys, r.Key)
	}
	if strings.Join(keys, ",") != "on,prompt" {
		t.Errorf("keys %v, want on and prompt: a field the saved task leaves out has no key to point at", keys)
	}
	if rows := (&server{}).specReading(domain.TaskSpec{}); len(rows) != 0 {
		t.Errorf("an empty saved task reads back %d rows", len(rows))
	}
}

func TestTheRowsOfASavedTaskUseThePortalsWordsNotTheYAMLKeys(t *testing.T) {
	for _, r := range (&server{}).specReading(readingSpec(t)) {
		for _, bad := range []string{"forge", "team", "spec", "harness"} {
			if strings.Contains(strings.ToLower(r.Label), bad) {
				t.Errorf("row %q says %q, the word TERMS.md keeps to the YAML key", r.Label, bad)
			}
		}
	}
}

func TestTheYAMLEditorOfASavedTaskHasTheReadingBesideItAndItsRowsPointAtKeys(t *testing.T) {
	t.Parallel()
	h, _, _ := formReplica(t, reviewSpec(t))
	body := call(h, http.MethodGet, "/task-specs/review?view=yaml", nil).Body.String()
	hasAll(t, body, `id="reading"`, `aria-label="What this saved task does"`, `data-key="permissions.forge"`, "GitHub access", ">permissions.forge<",
		`data-key="permissions.hosts"`, `data-key="prompt"`, "api.osv.dev")
	if strings.Contains(body, `data-key="results"`) {
		t.Errorf("a row for a field the saved task does not set")
	}
}

func TestSavingASavedTaskDrawsItsReadingAgainBesideTheNewText(t *testing.T) {
	t.Parallel()
	h, _, forms := formReplica(t, reviewSpec(t))
	forms.specs["name: Review\nprompt: x\n"] = domain.TaskSpec{Name: "Review", Prompt: "x"}
	w := formPut(h, url.Values{"base": {"1"}, "text": {"name: Review\nprompt: x\n"}})
	hasAll(t, w.Body.String(), `id="reading"`, `hx-swap-oob="true"`, `data-key="prompt"`)
	if strings.Contains(w.Body.String(), `data-key="permissions.forge"`) {
		t.Errorf("the reading still has the row of a key the new text no longer has")
	}
}
