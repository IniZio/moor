package web

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// targetSettings is the target of a call that changes the organisation settings.
const targetSettings = "settings"

type personProposeArgs struct {
	Target string         `json:"target,omitempty" jsonschema:"the document to change: task_spec, a saved task, or settings, the organisation settings; left out, task_spec"`
	Task   string         `json:"task,omitempty" jsonschema:"for task_spec, the saved task, by its name or its slug, such as PR evidence or pr-evidence; never with settings"`
	Note   string         `json:"note,omitempty" jsonschema:"the title line, then why the change is worth making"`
	Text   *string        `json:"text,omitempty" jsonschema:"only to rewrite the whole document: its whole new text; change keys with edits"`
	Edits  []proposedEdit `json:"edits,omitempty" jsonschema:"the keys to change, each set to its whole new value or removed; every other line stays as it is"`
}

// proposalDoc is what differs between the documents a person's agent proposes a change of: what a call must give or leave
// out to name it, how to find its file, how to word it, and for the settings how to read it.
type proposalDoc struct {
	task func(in personProposeArgs) string
	file func(ctx context.Context, s *server, in personProposeArgs) (file, refusal string, err error)
	noun func(file string) string
	read func(ctx context.Context, s *server) (*mcp.CallToolResult, error)
}

var proposalDocs = map[string]proposalDoc{
	targetTaskSpec: {
		task: func(in personProposeArgs) string {
			if strings.TrimSpace(in.Task) == "" {
				return "give task, the saved task to change, with target task_spec\n"
			}
			return ""
		},
		file: func(ctx context.Context, s *server, in personProposeArgs) (string, string, error) {
			return s.savedTaskFile(ctx, in.Task)
		},
		noun: func(file string) string { return "saved task " + string(domain.SavedName(file)) },
	},
	targetSettings: {
		task: func(in personProposeArgs) string {
			if in.Task != "" {
				return "give task or target settings, not both\n"
			}
			return ""
		},
		file: func(context.Context, *server, personProposeArgs) (string, string, error) {
			return domain.SettingsDoc, "", nil
		},
		noun: func(string) string { return "the organisation settings" },
		read: func(ctx context.Context, s *server) (*mcp.CallToolResult, error) { return readSettings(ctx, s, "note") },
	},
}

func (p personScope) addProposeTool(s *server, m *mcp.Server) {
	schema, err := jsonschema.For[personProposeArgs](nil)
	if err != nil {
		panic(fmt.Sprintf("the person propose tool's schema: %v", err))
	}
	schema.AdditionalProperties = nil
	mcp.AddTool(m, &mcp.Tool{Name: "propose", InputSchema: schema, Description: "Propose a change to a saved task or to the organisation settings, which a person applies or drops. " +
		"Give target task_spec with task, the saved task by its name or slug, or target settings with no task; left out, the target is task_spec. " +
		"Give note and the change: edits, each a dotted key and its whole new value as YAML, or remove, such as " + editsExample + "; " +
		"give text, never with edits, only to rewrite the whole document. A rule whose name holds a dot is changed with text. " +
		"Read a saved task's text with saved_task_read first. " +
		"Target settings with no change reads the newest organisation settings. The answer gives the address to pass to the person. At most 1 MiB in all."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in personProposeArgs) (*mcp.CallToolResult, any, error) {
			return p.propose(p.in(ctx), s, in)
		})
}

func (p personScope) propose(ctx context.Context, s *server, in personProposeArgs) (*mcp.CallToolResult, any, error) {
	target := cmp.Or(in.Target, targetTaskSpec)
	doc, ok := proposalDocs[target]
	if !ok {
		return toolRefusal(fmt.Sprintf("give target task_spec, for a saved task, or settings, for the organisation settings, not %q\n", in.Target)), nil, nil
	}
	if target == targetTaskSpec {
		in.Target = ""
	}
	if refusal := doc.refusal(target, in); refusal != "" {
		return toolRefusal(refusal), nil, nil
	}
	if in.Text == nil && len(in.Edits) == 0 {
		res, err := doc.read(ctx, s)
		return res, nil, err
	}
	return p.keep(ctx, s, doc, in)
}

// refusal is why the call in is not one whole proposal of the document, or a read of it: its words, empty for a call that is.
func (d proposalDoc) refusal(target string, in personProposeArgs) string {
	_, size := proposeArgs{Why: in.Note, Text: in.Text, Edits: in.Edits}.parts()
	none := in.Text == nil && len(in.Edits) == 0
	switch refusal := d.task(in); {
	case refusal != "":
		return refusal
	case in.Text != nil && len(in.Edits) > 0:
		return editsOrText
	case none && d.read != nil:
		return ""
	case none:
		return noChange[target]
	case strings.TrimSpace(in.Note) == "":
		return "a proposal needs its note: the title line, then the reason\n"
	case domain.HiddenWordsLine(in.Note) > 0:
		return hiddenWords("note", in.Note)
	case size > maxProposal:
		return tooBig
	}
	return ""
}

// keep asks the portal to keep the call in as a proposal with no task, unless nobody would decide it.
func (p personScope) keep(ctx context.Context, s *server, doc proposalDoc, in personProposeArgs) (*mcp.CallToolResult, any, error) {
	file, refusal, err := doc.file(ctx, s, in)
	if refusal != "" || err != nil {
		return toolRefusal(refusal), nil, err
	}
	ask := domain.Ask{Key: proposalKey(struct {
		By domain.Person
		personProposeArgs
	}{p.person, in}), Kind: domain.AskPropose, Text: in.Note, From: p.person}
	ask.Spec, ask.SpecEdits = proposeArgs{Text: in.Text, Edits: in.Edits}.specChange()
	ask.Spec.File = file
	if nobody, err := s.nobodyDecides(ctx, nil, ask); err != nil || nobody {
		return toolRefusal(nobodyLine("note", ask.Text)), nil, err
	}
	got, err := s.deps.Asks.ProposeTaskless(ctx, ask)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	if !got.Open() {
		return toolText(proposedBefore(got)), nil, nil
	}
	at := fmt.Sprintf("/inbox?item=ask-%d", got.ID)
	return toolText(fmt.Sprintf("Proposed a change to %s over v%d. A person applies or drops it at %s\n", doc.noun(file), got.Spec.Base, strings.TrimRight(s.cfg.PublicURL, "/")+at)), nil, nil
}

// nobodyLine is the refusal of a proposal that reaches nobody who decides it: its words, with the name of the field that
// holds the reason and can name a person. A reason that writes an @ login says none matches a person who decides, and
// repeats nothing of what it wrote.
func nobodyLine(field, reason string) string {
	if domain.WritesMention(reason) {
		return "nobody can decide this yet, no @ login in " + field + " matches a person who decides, name a person who decides in " + field + " with an @ before their login\n"
	}
	return "nobody can decide this yet, name a person who decides in " + field + " with an @ before their login\n"
}

// nobodyDecides tells whether the proposal ask reaches nobody: no person who decides is told of it, by task when it has
// one, or by the document it changes when it has none. A portal with no Notify tells nobody.
func (s *server) nobodyDecides(ctx context.Context, task *domain.Task, ask domain.Ask) (bool, error) {
	if s.deps.Notify == nil {
		return true, nil
	}
	var tasks []domain.Task
	if task != nil {
		tasks = []domain.Task{*task}
	}
	aud, _, err := s.audience(ctx, tasks)
	if err != nil {
		return false, err
	}
	if task == nil {
		return len(aud.TasklessTo(ask).To) == 0, nil
	}
	return len(aud.AskTo(*task, ask).To) == 0, nil
}

// settingsEditsHint is how the read of the settings says to change them.
const settingsEditsHint = `edits, each a key and its whole new value as YAML, such as edits: [{"key": "rules.example.hosts", "value": "[api.example.com]"}]. Give text only to rewrite the whole document`

// readSettings is the newest organisation settings as the agent reads them to propose a change; reason names the field
// that holds the reason of a proposal, which the scopes call differently.
func readSettings(ctx context.Context, s *server, reason string) (*mcp.CallToolResult, error) {
	if s.deps.Settings == nil {
		return toolRefusal(domain.NoSettings + "\n"), nil
	}
	v, err := s.deps.Settings.Current(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the organisation settings: %w", err)
	}
	text := v.Text
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return toolText(fmt.Sprintf("the organisation settings v%d follow. To change them, call propose again with target settings, %s and %s.\n```yaml\n%s```\n", v.N, reason, settingsEditsHint, text)), nil
}
