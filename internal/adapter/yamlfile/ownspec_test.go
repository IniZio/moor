package yamlfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

var awkwardPrompts = map[string]string{
	"plain":               "fix the build",
	"leading spaces":      "   indented first\nthen flush",
	"colon space":         "key: value\nmore: x",
	"hash":                "# heading\nnot a #comment",
	"tabs":                "\tcol1\tcol2\n\tnext",
	"crlf":                "line one\r\nline two\r\n",
	"pipe start":          "| table | row |",
	"folded start":        "> quoted\n>> twice",
	"long line":           strings.Repeat("word ", 400) + "end",
	"non-ascii":           "修正 ビルド — ünïcödé 🚀",
	"trailing newline":    "do it\n",
	"trailing newlines":   "do it\n\n\n",
	"no trailing newline": "do it",
	"blank lines inside":  "a\n\n\nb",
	"quotes":              "say \"hi\" and 'bye' \\ back",
	"document markers":    "---\n...\nbody",
	"whitespace line":     "a\n   \nb",
	"trailing spaces":     "a  \nb\t",
	"leading newlines":    "\n\nstart later",
	"control character":   "bell \a here\x7f",
}

func TestATasksOwnSpecReadsBackAsTheStartFormTyped(t *testing.T) {
	other := domain.Repo{Host: "gitlab.example", Path: "acme/lib"}
	picks := [][]domain.ForgeGrant{
		nil,
		{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}},
		{{Here: true, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}, {Repo: other, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	}
	reviews := []string{"", "check: it\n# twice\n", "  lead\tand trail  \n\n"}
	for name, prompt := range awkwardPrompts {
		for _, forge := range picks {
			for _, review := range reviews {
				for _, harness := range []string{"", domain.DefaultHarness} {
					form := domain.OwnSpecForm{Prompt: prompt, ReviewPrompt: review, Harness: harness, Forge: forge}
					checkOwnSpecReadsBack(t, name, form)
				}
			}
		}
	}
}

func checkOwnSpecReadsBack(t *testing.T, name string, form domain.OwnSpecForm) {
	t.Helper()
	text := domain.OwnSpecText(form)
	spec, err := yamlfile.ParseOwnSpec([]byte(text))
	if err != nil {
		t.Errorf("%s: %v in\n%s", name, err, text)
		return
	}
	if spec.Prompt != form.Prompt || spec.ReviewPrompt != form.ReviewPrompt || spec.Harness != form.Harness || !reflect.DeepEqual(spec.Forge, form.Forge) ||
		spec.Name != domain.SpecTitle(form.Prompt) {
		t.Errorf("%s: read back %+v from\n%s", name, spec, text)
	}
	if spec.On.WorkflowDispatch == nil || len(spec.On.WorkflowDispatch.Inputs) != 0 || spec.On.PullRequest != nil || len(spec.On.Schedule) != 0 ||
		len(spec.Repositories) != 0 || spec.Concurrency != (domain.Concurrency{}) {
		t.Errorf("%s: read back triggers %+v, repositories %v, concurrency %+v from\n%s", name, spec.On, spec.Repositories, spec.Concurrency, text)
	}
}

func TestATasksOwnSpecKeepsTemplateMarksAsLiteralText(t *testing.T) {
	cases := map[string]domain.OwnSpecForm{
		"env expression":         {Prompt: "use ${{ env.X }} here"},
		"unclosed expression":    {Prompt: "price ${{ not closed"},
		"inputs expression":      {Prompt: "use ${{ inputs.x }} here"},
		"event expression":       {Prompt: "on ${{ event.action }}"},
		"expression on the name": {Prompt: "${{ inputs.x }} first\nbody"},
		"review expression":      {Prompt: "p", ReviewPrompt: "check ${{ secrets.X }} and ${{ inputs.y }}"},
	}
	for name, form := range cases {
		text := domain.OwnSpecText(form)
		spec, err := yamlfile.ParseOwnSpec([]byte(text))
		if err != nil {
			t.Errorf("%s: %v in\n%s", name, err, text)
			continue
		}
		if spec.Prompt != form.Prompt || spec.ReviewPrompt != form.ReviewPrompt || spec.Name != domain.SpecTitle(form.Prompt) {
			t.Errorf("%s: read back %q, %q, named %q from\n%s", name, spec.Prompt, spec.ReviewPrompt, spec.Name, text)
		}
	}
}

func TestATasksOwnSpecOfAPromptJustUnderTheStartsCapReadsBack(t *testing.T) {
	const startCap = 2 << 20
	line := "a line of the prompt: with a colon, a # hash and ${{ a mark }}\n"
	prompt := strings.Repeat(line, (startCap-4096)/len(line))
	text := domain.OwnSpecText(domain.OwnSpecForm{Prompt: prompt, Harness: domain.DefaultHarness})
	spec, err := yamlfile.ParseOwnSpec([]byte(text))
	if err != nil {
		t.Fatalf("a %d byte prompt in a %d byte spec: %v", len(prompt), len(text), err)
	}
	if spec.Prompt != prompt {
		t.Fatalf("a %d byte prompt read back as %d bytes", len(prompt), len(spec.Prompt))
	}
}

func TestATasksOwnSpecIsNamedByItsPromptsFirstLine(t *testing.T) {
	cases := map[string]domain.SpecName{
		"fix the build\nthen more":      "fix the build",
		"\n  fix it  \n":                "fix it",
		"a\tb":                          "a b",
		strings.Repeat("x", 100) + "\n": domain.SpecName(strings.Repeat("x", 80)),
		"\x01\nbody":                    "prompt",
	}
	for prompt, want := range cases {
		if got := domain.SpecTitle(prompt); got != want {
			t.Errorf("%q named %q, want %q", prompt, got, want)
		}
		if _, err := domain.ParseSpecName(string(domain.SpecTitle(prompt))); err != nil {
			t.Errorf("%q: %v", prompt, err)
		}
	}
}
