package web

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// readLine is one value of a field in plain words: a name or a path in mono, a muted note after it.
type readLine struct {
	Text, Note  string
	Mono, Muted bool
}

// readRow is one field a saved task sets, read back in plain words beside the YAML. Key is its path in the document,
// which the editor puts its cursor on when the row is clicked.
type readRow struct {
	Label, Key string
	Lines      []readLine
	Words      []savedResult
}

// specReading is the rows beside a saved task's editor. A text that does not read as a saved task has none, which hides
// the aside.
type specReading struct{ Rows []readRow }

// reader reads the field at Key from a spec. It returns nothing for a field the spec leaves out, which then has no row.
type reader struct {
	Key, Label string
	Read       func(s *server, spec domain.TaskSpec) ([]readLine, []savedResult)
}

// readers is the one table of fields a saved task reads back, in the order the aside lists them.
var readers = []reader{
	{"on", "Starts", readStarts},
	{"repositories", "Runs on", readRepositories},
	{"harness", "Agent", readAgent},
	{"concurrency", "If a run starts during another", readConcurrency},
	{"boxes", "Holds at once", readBoxes},
	{"permissions.forge", "GitHub access", readGitHub},
	{"permissions.hosts", "Hosts it may reach", readHosts},
	{"permissions.push_default", "May push to the default branch", readPushDefault},
	{"permissions.forge", "May push to a branch", readPushRules},
	{"permissions.tasks", "May start", readTasks},
	{"results", "Results", readResults},
	{"outputs", "Outputs", readOutputs},
	{"check", "Check", readCheck},
	{"notify", "Also tells", readNotify},
	{"prompt", "Prompt", func(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
		return readPrompt(spec.Prompt, true), nil
	}},
	{"review", "Self-check", func(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
		return readPrompt(spec.ReviewPrompt, false), nil
	}},
}

// specReading reads a saved task back, one row for each field in readers it sets.
func (s *server) specReading(spec domain.TaskSpec) []readRow {
	var rows []readRow
	for _, r := range readers {
		if lines, words := r.Read(s, spec); len(lines)+len(words) > 0 {
			rows = append(rows, readRow{Label: r.Label, Key: r.Key, Lines: lines, Words: words})
		}
	}
	return rows
}

// readingOf reads the saved task a text holds, and nothing for a text that does not read as one.
func (s *server) readingOf(text string) *specReading {
	spec, err := s.deps.TaskSpecs.Check(text)
	if err != nil {
		return &specReading{}
	}
	return &specReading{Rows: s.specReading(spec)}
}

func readStarts(s *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	if spec.On.PullRequest == nil && len(spec.On.Schedule) == 0 && spec.On.WorkflowDispatch == nil {
		return nil, nil
	}
	starts := s.startsShort(spec)
	text := strings.ToUpper(starts.Text[:1]) + starts.Text[1:]
	if spec.On.WorkflowDispatch != nil && starts.Glyph != "hand" {
		text += ", or by hand"
	}
	lines := []readLine{{Text: text}}
	if pr := spec.On.PullRequest; pr != nil && len(pr.Repositories) > 0 {
		names := make([]string, len(pr.Repositories))
		for i, r := range pr.Repositories {
			names[i] = r.Name()
		}
		lines = append(lines, readLine{Text: strings.Join(names, ", "), Muted: true})
	}
	return lines, nil
}

func readRepositories(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, p := range paths(spec.Repositories) {
		lines = append(lines, readLine{Text: p, Mono: true})
	}
	return lines, nil
}

func readAgent(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	if spec.Harness == "" {
		return nil, nil
	}
	name, _ := agentName(spec.Harness, "", false)
	lines := []readLine{{Text: name}}
	if spec.Model != "" {
		lines = append(lines, readLine{Text: spec.Model, Mono: true})
	}
	return lines, nil
}

func readConcurrency(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	if !spec.Concurrency.CancelInProgress {
		return nil, nil
	}
	return []readLine{{Text: "The older run stops"}}, nil
}

// readBoxes says how many Boxes a task of the saved task holds, and nothing for a saved task that does not say.
func readBoxes(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	switch spec.Boxes {
	case 0:
		return nil, nil
	case 1:
		return []readLine{{Text: "1 Box"}}, nil
	}
	return []readLine{{Text: fmt.Sprintf("%d Boxes", spec.Boxes)}}, nil
}

// grantRepo names the repository of a grant for a line: the one the run started on, or the repository's path in mono.
func grantRepo(g domain.ForgeGrant) (text string, mono bool) {
	if g.Here {
		return "Its own repository", false
	}
	return string(g.Repo.Path), true
}

func readGitHub(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, g := range spec.Forge {
		acts := make([]string, len(g.Actions))
		for i, a := range g.Actions {
			acts[i] = forgeWords[a][0]
			if acts[i] == "" {
				acts[i] = string(a)
			}
		}
		text, mono := grantRepo(g)
		lines = append(lines, readLine{Text: text, Note: strings.Join(acts, ", "), Mono: mono})
	}
	return lines, nil
}

func readHosts(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, h := range spec.Hosts {
		lines = append(lines, readLine{Text: h.Host.String(), Note: hostWhat(h.Allow), Mono: true})
	}
	return lines, nil
}

func readPushDefault(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, g := range spec.Forge {
		if len(g.DefaultPaths) > 0 {
			text, mono := grantRepo(g)
			lines = append(lines, readLine{Text: text, Note: "only " + strings.Join(g.DefaultPaths, ", "), Mono: mono})
		}
	}
	return lines, nil
}

// readPushRules reads the push rules, one line each: the repository, and its branches with the paths they are held to.
func readPushRules(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, g := range spec.Forge {
		text, mono := grantRepo(g)
		for _, r := range g.Pushes {
			lines = append(lines, readLine{Text: text, Note: r.String(), Mono: mono})
		}
	}
	return lines, nil
}

func readTasks(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, name := range spec.Tasks {
		lines = append(lines, readLine{Text: string(name)})
	}
	return lines, nil
}

func readResults(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var words []savedResult
	for _, w := range spec.Results {
		words = append(words, savedResult{Word: w.Word, Outcome: string(w.Outcome), Glyph: outcomeGlyph(w.Outcome), Tone: outcomeTone(w.Outcome)})
	}
	return nil, words
}

// readOutputs lists the outputs a saved task declares, one line each: its name and type, and the columns of a table.
func readOutputs(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, o := range spec.Outputs.Outputs() {
		text := o.Name() + " (" + string(o.Type())
		if cols := o.ColumnNames(); len(cols) > 0 {
			text += ": " + strings.Join(cols, ", ")
		}
		lines = append(lines, readLine{Text: text + ")"})
	}
	return lines, nil
}

// readCheck says which column of which output the task's check follows.
func readCheck(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	output, column, ok := spec.Outputs.CheckFrom()
	if !ok {
		return nil, nil
	}
	return []readLine{{Text: output + " · " + column}}, nil
}

func readNotify(_ *server, spec domain.TaskSpec) ([]readLine, []savedResult) {
	var lines []readLine
	for _, n := range spec.Notify {
		lines = append(lines, readLine{Text: strings.ToUpper(string(n)[:1]) + string(n)[1:]})
	}
	return lines, nil
}

var promptExpr = regexp.MustCompile(`\$\{\{\s*([^\s}|]+)`)

// fillNames lists the values a prompt has filled in for each run, each once.
func fillNames(text string) []string {
	var names []string
	for _, m := range promptExpr.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	return names
}

// readPrompt counts a prompt's paragraphs and, when asked, names the values filled into it for each run.
func readPrompt(text string, fills bool) []readLine {
	n := len(paragraphs(text))
	if n == 0 {
		return nil
	}
	line := readLine{Text: fmt.Sprintf("%d paragraphs", n)}
	if n == 1 {
		line.Text = "1 paragraph"
	}
	if names := fillNames(text); fills && len(names) > 0 {
		line.Note = "fills in " + strings.Join(names, ", ")
	}
	return []readLine{line}
}
