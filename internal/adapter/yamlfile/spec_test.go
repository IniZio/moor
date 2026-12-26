package yamlfile_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func yml(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }

var exampleSpec = yml(
	"name: PR evidence",
	"repositories:            # optional; without it, every allowed repository",
	"  - example-org/shop-web",
	"on:",
	"  pull_request:",
	"    types: [opened, synchronize, reopened, ready_for_review]",
	"  schedule:",
	`    - cron: "0 6 * * 1"`,
	"  workflow_dispatch:",
	"concurrency:",
	"  cancel-in-progress: true",
	"prompt: |",
	"  Show evidence for ${{ event.pull_request.html_url }}",
	"  at ${{ event.pull_request.head.sha }}.",
	"review: |",
	"  Check your page, fix what fails, then publish again.",
)

func TestParseTaskSpecExample(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(exampleSpec)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.TaskSpec{
		Name:         "PR evidence",
		Repositories: []domain.Repo{{Host: "github.com", Path: "example-org/shop-web"}},
		On: domain.On{
			PullRequest:      &domain.PullRequestOn{Types: []domain.PullRequestType{domain.PROpened, domain.PRSynchronize, domain.PRReopened, domain.PRReadyForReview}},
			Schedule:         []domain.ScheduleOn{{Cron: "0 6 * * 1"}},
			WorkflowDispatch: &domain.DispatchOn{},
		},
		Concurrency:  domain.Concurrency{CancelInProgress: true},
		Prompt:       "Show evidence for ${{ event.pull_request.html_url }}\nat ${{ event.pull_request.head.sha }}.\n",
		ReviewPrompt: "Check your page, fix what fails, then publish again.\n",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	filled, err := got.Fill([]byte(`{"pull_request":{"html_url":"https://forge.example/pull/7","head":{"sha":"abc"}}}`), nil)
	if err != nil || filled.Prompt != "Show evidence for https://forge.example/pull/7\nat abc.\n" {
		t.Fatalf("filled %q, %v", filled.Prompt, err)
	}
}

func TestParseTaskSpecReadsTheEventRepositories(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml(
		"name: a",
		"repositories: [example-org/shop-web, example-org/shop-api]",
		"on:",
		"  pull_request:",
		"    types: [opened]",
		"    repositories: [example-org/shop-web, forge.example/team/app]",
		"  workflow_dispatch:",
		"prompt: p",
	))
	want := &domain.PullRequestOn{
		Types:        []domain.PullRequestType{domain.PROpened},
		Repositories: []domain.Repo{{Host: "github.com", Path: "example-org/shop-web"}, {Host: "forge.example", Path: "team/app"}},
	}
	if err != nil || !reflect.DeepEqual(got.On.PullRequest, want) || len(got.Repositories) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = yamlfile.ParseTaskSpec(yml("name: a", "on:", "  pull_request:", "    repositories: [example-org/shop-web]", "prompt: p"))
	if err != nil || len(got.On.PullRequest.Types) != 0 || len(got.On.PullRequest.Repositories) != 1 {
		t.Fatalf("event repositories without types: %+v, %v", got.On.PullRequest, err)
	}
}

func TestParseTaskSpecReadsTheForgePermissions(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:", `    ".": [push, pull_request]`, "prompt: p"))
	if err != nil || !reflect.DeepEqual(got.Forge, []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}}) {
		t.Fatalf("forge %v, %v", got.Forge, err)
	}
	for _, empty := range [][]byte{
		yml("name: a", "on:", "  workflow_dispatch:", "prompt: p"),
		yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "prompt: p"),
		yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge: {}", "prompt: p"),
	} {
		if got, err := yamlfile.ParseTaskSpec(empty); err != nil || got.Forge != nil {
			t.Errorf("forge %v, %v for %q", got.Forge, err, empty)
		}
	}
}

func TestParseTaskSpecMinimalAndOptions(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  pull_request:", "prompt: p"))
	want := domain.TaskSpec{Name: "a", On: domain.On{PullRequest: &domain.PullRequestOn{}}, Prompt: "p"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = yamlfile.ParseTaskSpec(yml(
		"name: 審查",
		"repositories: [forge.example/team/sub/app, Example-Org/Shop-Web]",
		"on:",
		"  workflow_dispatch:",
		"    inputs:",
		"      env:",
		"        description: Where to run",
		"        default: staging",
		"        required: true",
		"      verbose:",
		"      count:",
		"        default: 3",
		"  schedule:",
		"    - cron: '*/5 9-17 * * mon-fri'",
		"    - cron: 0 0 1 jan *",
		"concurrency:",
		"  cancel-in-progress: false",
		"prompt: >",
		"  one",
		"  two",
	))
	staging, three := "staging", "3"
	want = domain.TaskSpec{
		Name:         "審查",
		Repositories: []domain.Repo{{Host: "forge.example", Path: "team/sub/app"}, {Host: "github.com", Path: "example-org/shop-web"}},
		On: domain.On{
			Schedule: []domain.ScheduleOn{{Cron: "*/5 9-17 * * mon-fri"}, {Cron: "0 0 1 jan *"}},
			WorkflowDispatch: &domain.DispatchOn{Inputs: []domain.Input{
				{Name: "env", Description: "Where to run", Default: &staging, Required: true},
				{Name: "verbose"},
				{Name: "count", Default: &three},
			}},
		},
		Prompt: "one two\n",
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v\nwant %+v", got, err, want)
	}
}

const skeleton = "name: a\non:\n  workflow_dispatch:\nprompt: p\n"

type errorCase struct {
	name string
	in   string
	line int
	msg  string
}

var specErrorCases = []errorCase{
	{"empty file", "", 1, "empty"},
	{"comment only", "# nothing\n", 1, "empty"},
	{"not a mapping", "- a\n", 1, "must be a mapping"},
	{"unknown top key", skeleton + "branches: [x]\n", 5, `unknown key "branches"`},
	{"unknown event", "name: a\non:\n  push:\nprompt: p\n", 3, `unknown key "push"`},
	{"unknown pull_request key", "name: a\non:\n  pull_request:\n    branches: [main]\nprompt: p\n", 4, `unknown key "branches"`},
	{"unknown schedule key", "name: a\non:\n  schedule:\n    - cron: '* * * * *'\n      tz: x\nprompt: p\n", 5, `unknown key "tz"`},
	{"unknown concurrency key", skeleton + "concurrency:\n  group: x\n", 6, `unknown key "group"`},
	{"bad host in permissions", skeleton + "permissions:\n  hosts:\n    - \"bad host!\"\n", 7, `host "bad host!" is not a host name`},
	{"model host in permissions", skeleton + "permissions:\n  hosts: [api.anthropic.com]\n", 6, "api.anthropic.com is a model vendor's host"},
	{"forge host alone in permissions", skeleton + "permissions:\n  hosts:\n    - github.com\n", 7, "github.com is GitHub's host: list the requests the task makes on it"},
	{"host listed twice in permissions", skeleton + "permissions:\n  hosts: [a.example.org, a.example.org]\n", 6, "listed twice"},
	{"unknown input key", "name: a\non:\n  workflow_dispatch:\n    inputs:\n      env:\n        kind: x\nprompt: p\n", 6, `unknown key "kind"`},
	{"unknown dispatch key", "name: a\non:\n  workflow_dispatch:\n    branches: x\nprompt: p\n", 4, `unknown key "branches"`},
	{"repeated key", "name: a\nname: b\non:\n  workflow_dispatch:\nprompt: p\n", 2, `"name" is repeated`},
	{"key that is not text", "[a]: b\n", 1, "not text"},
	{"name is a number", "name: 12\non:\n  workflow_dispatch:\nprompt: p\n", 1, "name must be text"},
	{"name is a list", "name: [a]\non:\n  workflow_dispatch:\nprompt: p\n", 1, "name must be text"},
	{"name is null", "name:\non:\n  workflow_dispatch:\nprompt: p\n", 1, "name must be text"},
	{"name has two lines", "name: \"a\\nb\"\non:\n  workflow_dispatch:\nprompt: p\n", 1, "one line"},
	{"name is blank", "name: ''\non:\n  workflow_dispatch:\nprompt: p\n", 1, "one line"},
	{"missing name", "on:\n  workflow_dispatch:\nprompt: p\n", 1, `missing required key "name"`},
	{"missing on", "name: a\nprompt: p\n", 1, `missing required key "on"`},
	{"missing prompt", "name: a\non:\n  workflow_dispatch:\n", 1, `missing required key "prompt"`},
	{"on without events", "name: a\non: {}\nprompt: p\n", 2, "at least one event"},
	{"on is empty", "name: a\non:\nprompt: p\n", 2, "on must be a mapping"},
	{"on is text", "name: a\non: push\nprompt: p\n", 2, "on must be a mapping"},
	{"on is a list", "name: a\non: [push]\nprompt: p\n", 2, "on must be a mapping"},
	{"cron with too few fields", "name: a\non:\n  schedule:\n    - cron: '* * * *'\nprompt: p\n", 4, "cron"},
	{"cron out of range", "name: a\non:\n  schedule:\n    - cron: '61 * * * *'\nprompt: p\n", 4, "above maximum"},
	{"cron is a number", "name: a\non:\n  schedule:\n    - cron: 5\nprompt: p\n", 4, "cron must be text"},
	{"second cron is bad", "name: a\non:\n  schedule:\n    - cron: '* * * * *'\n    - cron: nope\nprompt: p\n", 5, "cron"},
	{"schedule entry without cron", "name: a\non:\n  schedule:\n    - {}\nprompt: p\n", 4, `missing required key "cron"`},
	{"schedule is text", "name: a\non:\n  schedule: nightly\nprompt: p\n", 3, "schedule must be a list"},
	{"schedule is empty", "name: a\non:\n  schedule: []\nprompt: p\n", 3, "at least one cron"},
	{"schedule entry is text", "name: a\non:\n  schedule:\n    - nightly\nprompt: p\n", 4, "must be a mapping"},
	{"unknown pull_request type", "name: a\non:\n  pull_request:\n    types: [opened, merged]\nprompt: p\n", 4, `unknown pull_request type "merged"`},
	{"repeated pull_request type", "name: a\non:\n  pull_request:\n    types:\n      - opened\n      - opened\nprompt: p\n", 6, "listed twice"},
	{"types is text", "name: a\non:\n  pull_request:\n    types: opened\nprompt: p\n", 4, "types must be a list"},
	{"types is empty", "name: a\non:\n  pull_request:\n    types: []\nprompt: p\n", 4, "types is empty"},
	{"event repositories is text", "name: a\non:\n  pull_request:\n    repositories: a/b\nprompt: p\n", 4, "must be a list"},
	{"event repositories is empty", "name: a\non:\n  pull_request:\n    repositories: []\nprompt: p\n", 4, "repositories is empty"},
	{"event repository listed twice", "name: a\non:\n  pull_request:\n    repositories: [example-org/shop, github.com/Example-Org/Shop]\nprompt: p\n", 4, "listed twice"},
	{"event repository without owner", "name: a\non:\n  pull_request:\n    repositories: [shop]\nprompt: p\n", 4, "shop"},
	{"unknown key beside event repositories", "name: a\non:\n  pull_request:\n    repositories: [example-org/shop]\n    paths: [x]\nprompt: p\n", 5, `unknown key "paths"`},
	{"event repositories under schedule", "name: a\non:\n  schedule:\n    - cron: '* * * * *'\n      repositories: [example-org/shop]\nprompt: p\n", 5, `unknown key "repositories"`},
	{"type is a number", "name: a\non:\n  pull_request:\n    types: [1]\nprompt: p\n", 4, "must be text"},
	{"repository without owner", "name: a\nrepositories:\n  - example-org/shop-web\n  - shop-web\non:\n  workflow_dispatch:\nprompt: p\n", 4, "shop-web"},
	{"repository with a scheme", "name: a\nrepositories: [https://github.com/a/b]\non:\n  workflow_dispatch:\nprompt: p\n", 2, "https"},
	{"repository listed twice", "name: a\nrepositories:\n  - example-org/shop\n  - github.com/Example-Org/Shop\non:\n  workflow_dispatch:\nprompt: p\n", 4, "listed twice"},
	{"repositories is text", "name: a\nrepositories: a/b\non:\n  workflow_dispatch:\nprompt: p\n", 2, "must be a list"},
	{"repositories is empty", "name: a\nrepositories: []\non:\n  workflow_dispatch:\nprompt: p\n", 2, "repositories is empty"},
	{"repository is a map", "name: a\nrepositories:\n  - {a: b}\non:\n  workflow_dispatch:\nprompt: p\n", 3, "must be text"},
	{"prompt is a number", "name: a\non:\n  workflow_dispatch:\nprompt: 5\n", 4, "prompt must be text"},
	{"prompt is a list", "name: a\non:\n  workflow_dispatch:\nprompt: [a]\n", 4, "prompt must be text"},
	{"prompt is blank", "name: a\non:\n  workflow_dispatch:\nprompt: '  '\n", 4, "prompt is empty"},
	{"review is a number", skeleton + "review: 1\n", 5, "review must be text"},
	{"expression in a literal block", "name: a\non:\n  workflow_dispatch:\nprompt: |\n  first\n  ${{ secrets.X }}\n", 6, "secrets.X"},
	{"expression on the first line of a block", "name: a\non:\n  workflow_dispatch:\nprompt: |\n  ${{ env.X }}\n", 5, "env.X"},
	{"expression in a quoted prompt", "name: a\non:\n  workflow_dispatch:\nprompt: \"go ${{ x.y }}\"\n", 4, "x.y"},
	{"expression not closed", "name: a\non:\n  workflow_dispatch:\nprompt: p\nreview: |\n  ok\n  ${{ event.a\n", 7, "not closed"},
	{"expression in review", skeleton + "review: ${{ inputs }}\n", 5, "inputs"},
	{"cancel-in-progress is not a flag", skeleton + "concurrency:\n  cancel-in-progress: maybe\n", 6, "true or false"},
	{"concurrency is text", skeleton + "concurrency: a\n", 5, "must be a mapping"},
	{"inputs is a list", "name: a\non:\n  workflow_dispatch:\n    inputs: [a]\nprompt: p\n", 4, "inputs must be a mapping"},
	{"input is text", "name: a\non:\n  workflow_dispatch:\n    inputs:\n      env: staging\nprompt: p\n", 5, "must be a mapping"},
	{"input name with a dot", "name: a\non:\n  workflow_dispatch:\n    inputs:\n      a.b:\nprompt: p\n", 5, "a.b"},
	{"input required is text", "name: a\non:\n  workflow_dispatch:\n    inputs:\n      env:\n        required: sure\nprompt: p\n", 6, "true or false"},
	{"input default is a list", "name: a\non:\n  workflow_dispatch:\n    inputs:\n      env:\n        default: [a]\nprompt: p\n", 6, "single value"},
	{"input description is a number", "name: a\non:\n  workflow_dispatch:\n    inputs:\n      env:\n        description: 4\nprompt: p\n", 6, "must be text"},
	{"permissions is a list", skeleton + "permissions: [push]\n", 5, "must be a mapping"},
	{"unknown permissions key", skeleton + "permissions:\n  secrets: [x]\n", 6, `unknown key "secrets"`},
	{"unknown forge action", skeleton + "permissions:\n  forge:\n    \".\": [merge]\n", 7, `unknown GitHub access "merge"`},
	{"pull_request without push", skeleton + "permissions:\n  forge:\n    \".\": [pull_request]\n", 7, "pull_request needs push"},
	{"results is empty", skeleton + "results: {}\n", 5, "results lists no word: leave the key out for the default words, Pass, Fail, Looks off, Blocked, Skipped"},
	{"results is a list", skeleton + "results: [Pass]\n", 5, "results must be a mapping"},
	{"an outcome is not text", skeleton + "results:\n  Pass: [pass]\n", 6, `the outcome of "Pass" must be text`},
	{"outputs is empty", skeleton + "outputs: {}\n", 5, "outputs lists no output: leave the key out to publish any page or file"},
	{"outputs is a list", skeleton + "outputs: [report]\n", 5, "outputs must be a mapping"},
	{"output is text", skeleton + "outputs:\n  report: page\n", 6, "output report must be a mapping"},
	{"output without a type", skeleton + "outputs:\n  report: {}\n", 6, `the output "report" has no type: write one of page, file, table, record`},
	{"output type is a list", skeleton + "outputs:\n  report:\n    type: [page]\n", 7, "the type of output report must be text"},
	{"unknown output type", skeleton + "outputs:\n  report:\n    type: sheet\n", 7, `the output "report" has the type "sheet", which is not one of page, file, table, record`},
	{"unknown key in an output", skeleton + "outputs:\n  report:\n    type: page\n    shape: wide\n", 8, `unknown key "shape" in output report`},
	{"columns on a page", skeleton + "outputs:\n  report:\n    type: page\n    columns:\n      a: {type: text}\n", 8, "has no columns: only a table or a record has columns"},
	{"table without columns", skeleton + "outputs:\n  cases:\n    type: table\n", 6, `the table "cases" has no columns`},
	{"columns is a list", skeleton + "outputs:\n  cases:\n    type: table\n    columns: [a]\n", 8, "columns of cases must be a mapping"},
	{"column without a type", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a: {}\n", 9, `the column "a" of "cases" has no type`},
	{"unknown column type", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a: {type: image}\n", 9, `has the type "image", which is not one of text, number, date, choice, files, link`},
	{"unknown key in a column", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: text\n        width: 4\n", 11, `unknown key "width" in column a`},
	{"choice without words", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a: {type: choice}\n", 9, "is a choice with no words"},
	{"choice word of no outcome", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: choice\n        of: {Pass: good}\n", 11, `stands for "good", which is not one of pass, fail, look, blocked, skip`},
	{"an outcome is a list", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: choice\n        of:\n          Pass: [pass]\n", 12, `the outcome of "Pass" must be text`},
	{"of on a text column", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: text\n        of: {Pass: pass}\n", 11, "has of, which only a choice column has"},
	{"unique is text", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: text\n        unique: sure\n", 11, "unique must be true or false"},
	{"unique in a record", skeleton + "outputs:\n  run:\n    type: record\n    columns:\n      a:\n        type: text\n        unique: true\n", 11, "which only a column of a table may be"},
	{"unique choice column", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: choice\n        of: {Pass: pass}\n        unique: true\n", 12, "but a choice column cannot be"},
	{"required_when names no column", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a:\n        type: text\n        required_when: {r: Pass}\n", 11, `names "r", which is not a choice column of "cases"`},
	{"required_when names two words", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      r:\n        type: choice\n        of: {Pass: pass, Fail: fail}\n      a:\n        type: text\n        required_when: {r: Pass, s: Fail}\n", 14, "names one column and one word, as {result: Pass}"},
	{"required_when names a word not there", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      r:\n        type: choice\n        of: {Pass: pass}\n      a:\n        type: text\n        required_when: {r: Gone}\n", 14, `names the word "Gone", which is not one of Pass`},
	{"required_when word is a list", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      r:\n        type: choice\n        of: {Pass: pass}\n      a:\n        type: text\n        required_when: {r: [Pass]}\n", 14, "the word of required_when must be text"},
	{"required with required_when", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      r:\n        type: choice\n        of: {Pass: pass}\n      a:\n        type: text\n        required: true\n        required_when: {r: Pass}\n", 15, "has both required and required_when: keep one"},
	{"output listed in two cases", skeleton + "outputs:\n  Cases: {type: file}\n  cases: {type: file}\n", 7, "is listed twice"},
	{"output name starts with a dash", skeleton + "outputs:\n  -a: {type: file}\n", 6, "is not one"},
	{"check is empty", skeleton + "check: {}\n", 5, `missing required key "from"`},
	{"check is text", skeleton + "check: cases.result\n", 5, "check must be a mapping"},
	{"check from is a list", skeleton + "check:\n  from: [a]\n", 6, "check.from must be text"},
	{"check from is blank", skeleton + "check:\n  from: ''\n", 6, `check.from is "": write the output and its column, as cases.result`},
	{"unknown key in check", skeleton + "check:\n  to: x\n", 6, `unknown key "to" in check`},
	{"check without outputs", skeleton + "check:\n  from: cases.result\n", 6, "check needs outputs"},
	{"check from without a column", skeleton + "outputs:\n  report: {type: page}\ncheck:\n  from: report\n", 8, `check.from is "report": write the output and its column, as cases.result`},
	{"check from an output not declared", skeleton + "outputs:\n  report: {type: page}\ncheck:\n  from: cases.result\n", 8, `check.from names the output "cases", which this saved task does not declare: it declares report`},
	{"check from a page", skeleton + "outputs:\n  report: {type: page}\ncheck:\n  from: report.result\n", 8, "which is a page output"},
	{"check from a text column", skeleton + "outputs:\n  cases:\n    type: table\n    columns:\n      a: {type: text}\ncheck:\n  from: cases.a\n", 11, "which is a text column: the check reads a choice column"},
	{"alias", "name: &x a\non:\n  workflow_dispatch:\nprompt: *x\n", 4, "aliases"},
	{"two documents", skeleton + "---\nname: b\n", 5, "second YAML document"},
	{"syntax error", "name: a\non: [\n", 2, "expected node content"},
	{"tab indentation", "name: a\non:\n\tworkflow_dispatch:\nprompt: p\n", 3, "cannot start any token"},
	{"too large", "name: a\n# " + strings.Repeat("x", 1<<20) + "\n", 0, "1 MiB"},
}

func TestParseTaskSpecErrors(t *testing.T) {
	for _, c := range specErrorCases {
		_, err := yamlfile.ParseTaskSpec([]byte(c.in))
		var pe yamlfile.ParseErrors
		if !errors.As(err, &pe) || !errors.Is(err, yamlfile.ErrInvalid) || len(pe) == 0 {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if pe[0].Line != c.line || !strings.Contains(pe[0].Msg, c.msg) {
			t.Errorf("%s: got line %d %q, want line %d containing %q", c.name, pe[0].Line, pe[0].Msg, c.line, c.msg)
		}
	}
}

// A parser's line can be the one before the real fault, so only a syntax error is marked Near.
func TestOnlyASyntaxErrorIsNear(t *testing.T) {
	for _, c := range []struct {
		name, in string
		near     bool
	}{
		{"syntax error", "name: a\non: [\n", true},
		{"tab indentation", "name: a\non:\n\tworkflow_dispatch:\nprompt: p\n", true},
		{"an entry shape problem", "name: a\non:\n  workflow_dispatch:\nprompt: p\npermissions: [push]\n", false},
		{"two documents", "name: a\non:\n  workflow_dispatch:\nprompt: p\n---\nname: b\n", false},
	} {
		_, err := yamlfile.ParseTaskSpec([]byte(c.in))
		var pe yamlfile.ParseErrors
		if !errors.As(err, &pe) || len(pe) == 0 || pe[0].Near != c.near {
			t.Errorf("%s: %v, want Near %v", c.name, err, c.near)
		}
	}
}

func TestParseTaskSpecReportsEveryProblem(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(yml(
		"name: 5",
		"on:",
		"  push:",
		"  schedule:",
		"    - cron: nope",
		"prompt: ${{ x }}",
		"extra: 1",
	))
	var pe yamlfile.ParseErrors
	if !errors.As(err, &pe) {
		t.Fatal(err)
	}
	var lines []int
	for _, p := range pe {
		lines = append(lines, p.Line)
	}
	if want := []int{3, 7, 1, 5, 6}; !reflect.DeepEqual(sorted(lines), sorted(want)) {
		t.Fatalf("lines %v from %v, want %v", lines, err, want)
	}
	if !strings.Contains(err.Error(), "line 5") || !strings.Contains(err.Error(), "line 7") {
		t.Fatalf("message %q", err)
	}
}

func sorted(in []int) []int {
	out := append([]int(nil), in...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

const outputsYAML = "name: a\non:\n  workflow_dispatch:\nprompt: p\n" + `outputs:
  report: { type: page }
  cases:
    type: table
    columns:
      case:     { type: text, unique: true }
      evidence: { type: files, required_when: { result: Pass } }
      result:
        type: choice
        of: { Pass: pass, Looks off: look, Fail: fail, Blocked: blocked }
      reason:   { type: text, required_when: { result: Blocked } }
check:
  from: cases.result
`

func TestParseTaskSpecReadsOutputs(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec([]byte(outputsYAML))
	if err != nil {
		t.Fatal(err)
	}
	d := got.Outputs
	if d.None() || d.Main().Name() != "report" || d.Main().Type() != domain.OutputPage || d.Names() != "report, cases" {
		t.Fatalf("declared %q, main %q (%s)", d.Names(), d.Main().Name(), d.Main().Type())
	}
	if o, ok := d.Output("cases"); !ok || o.Type() != domain.OutputTable {
		t.Errorf("cases = %v, %v", o, ok)
	}
	if words := d.CheckWords().List(); words != "Pass, Looks off, Fail, Blocked" || got.Words().List() != words {
		t.Errorf("check words %q, the task's words %q", words, got.Words().List())
	}
	if got.Results != nil {
		t.Errorf("results %v, want none", got.Results)
	}
	publishDecidedByColumns(t, d)
	if header, _, _ := strings.Cut(mustCheck(t, d).Drawn, "\n"); header != "| case | evidence | result | reason |" {
		t.Errorf("the columns are not drawn in the file's order: %q", header)
	}
}

func mustCheck(t *testing.T, d domain.Declared) domain.Checked {
	t.Helper()
	c, err := d.Check("cases", "cases.csv", []byte("case,evidence,result,reason\nlogin,,Fail,\n"), nil, []string{"report"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAnOwnSpecReadsOutputsToo(t *testing.T) {
	got, err := yamlfile.ParseOwnSpec([]byte(outputsYAML))
	if err != nil || got.Outputs.Names() != "report, cases" {
		t.Fatalf("%v, %v", got.Outputs.Names(), err)
	}
}

func TestATaskSpecWithResultsDeclaresNoOutputs(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec([]byte(skeleton + "results:\n  Pass: pass\n  Fail: fail\n"))
	if err != nil || !got.Outputs.None() || got.Words().List() != "Pass, Fail" || len(got.Results) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if got, err := yamlfile.ParseTaskSpec([]byte(skeleton)); err != nil || !got.Outputs.None() || got.Words().List() != domain.DefaultResultWords.List() {
		t.Errorf("a task with neither key: %v, %v", got.Outputs, err)
	}
}

func TestResultsAndOutputsInOneTaskSpecAreRefused(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec([]byte(outputsYAML + "results:\n  Pass: pass\n"))
	if !errors.Is(err, yamlfile.ErrInvalid) || !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), "results and outputs are both here") {
		t.Fatalf("got %v", err)
	}
}

func TestParseTaskSpecReportsEveryOutputsProblem(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(yml(
		"name: a", "on:", "  workflow_dispatch:", "prompt: p",
		"outputs:",
		"  one: {type: sheet}",
		"  two:",
		"    type: record",
		"    columns:",
		"      a:",
		"        type: text",
		"        unique: true",
		"      b: {type: image}",
	))
	var pe yamlfile.ParseErrors
	if !errors.As(err, &pe) {
		t.Fatal(err)
	}
	var lines []int
	for _, p := range pe {
		lines = append(lines, p.Line)
	}
	if want := []int{6, 12, 13}; !reflect.DeepEqual(sorted(lines), want) {
		t.Fatalf("lines %v from %v, want %v", lines, err, want)
	}
}

func TestATaskSpecListsItsResultWordsInItsOwnOrder(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "prompt: p", "results:",
		"  Pass: pass", "  Regression: fail", "  Already failing: skip", "  Looks off: look", "  Blocked: blocked"))
	if err != nil {
		t.Fatal(err)
	}
	want := domain.ResultWords{
		{Word: "Pass", Outcome: domain.OutcomePass},
		{Word: "Regression", Outcome: domain.OutcomeFail},
		{Word: "Already failing", Outcome: domain.OutcomeSkip},
		{Word: "Looks off", Outcome: domain.OutcomeLook},
		{Word: "Blocked", Outcome: domain.OutcomeBlocked},
	}
	if !reflect.DeepEqual(got.Results, want) {
		t.Errorf("results %+v, want %+v", got.Results, want)
	}
	if got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "prompt: p")); err != nil || got.Results != nil {
		t.Errorf("a spec with no results: %+v, %v", got.Results, err)
	}
}

func TestATaskSpecWhoseResultWordsAReaderCouldNotTellApartIsRefused(t *testing.T) {
	for _, c := range []struct{ results, want string }{
		{"  Pass: good", `stands for "good", which is not one of pass, fail, look, blocked, skip`},
		{"  Pass: pass\n  PASS: fail", `"PASS" is listed twice`},
	} {
		_, err := yamlfile.ParseTaskSpec([]byte("name: a\non:\n  workflow_dispatch:\nprompt: p\nresults:\n" + c.results + "\n"))
		if !errors.Is(err, yamlfile.ErrInvalid) || !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.results, err, c.want)
		}
	}
}
