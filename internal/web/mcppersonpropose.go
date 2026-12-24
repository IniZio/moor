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

// targetSettings is the target of a call that changes the organisation settings. The task scope's tool takes no such target.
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
		read: func(ctx context.Context, s *server) (*mcp.CallToolResult, error) { return readSettings(ctx, s) },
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
	case size > maxProposal:
		return "a proposal holds at most 1 MiB, and this one holds more\n"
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
	if nobody, err := s.nobodyDecides(ctx, ask); err != nil || nobody {
		return toolRefusal("nobody can decide this yet, a person saves the " + specNoun(ask.Spec.Kind()) + " once first\n"), nil, err
	}
	got, err := s.deps.Asks.ProposeSavedTask(ctx, ask)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	if !got.Open() {
		return toolText(fmt.Sprintf("This change was proposed before as ask %d, which ended as %s.\n", got.ID, got.Answer)), nil, nil
	}
	at := fmt.Sprintf("/inbox?item=ask-%d", got.ID)
	return toolText(fmt.Sprintf("Proposed a change to %s over v%d. A person applies or drops it at %s\n", doc.noun(file), got.Spec.Base, strings.TrimRight(s.cfg.PublicURL, "/")+at)), nil, nil
}

// nobodyDecides tells whether the proposal ask, which has no task, reaches nobody: no person who decides watches or saved
// its document, or is named in its note.
func (s *server) nobodyDecides(ctx context.Context, ask domain.Ask) (bool, error) {
	if s.deps.Notify == nil {
		return true, nil
	}
	aud, _, err := s.audience(ctx, nil)
	if err != nil {
		return false, err
	}
	return len(aud.TasklessTo(ask).To) == 0, nil
}

// settingsEditsHint is how the read of the settings says to change them.
const settingsEditsHint = `edits, each a key and its whole new value as YAML, such as edits: [{"key": "rules.example.hosts", "value": "[api.example.com]"}]. Give text only to rewrite the whole document`

func readSettings(ctx context.Context, s *server) (*mcp.CallToolResult, error) {
	if s.deps.Settings == nil {
		return toolRefusal("this portal keeps no organisation settings\n"), nil
	}
	v, err := s.deps.Settings.Current(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the organisation settings: %w", err)
	}
	text := v.Text
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return toolText(fmt.Sprintf("the organisation settings v%d follow. To change them, call propose again with target settings, note and %s.\n```yaml\n%s```\n", v.N, settingsEditsHint, text)), nil
}
