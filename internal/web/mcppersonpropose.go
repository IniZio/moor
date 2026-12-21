package web

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type personProposeArgs struct {
	Task  string         `json:"task" jsonschema:"the saved task, by its name or its slug, such as PR evidence or pr-evidence"`
	Note  string         `json:"note,omitempty" jsonschema:"the title line, then why the change is worth making"`
	Text  *string        `json:"text,omitempty" jsonschema:"only to rewrite the whole saved task: its whole new text; change keys with edits"`
	Edits []proposedEdit `json:"edits,omitempty" jsonschema:"the keys to change, each set to its whole new value or removed; every other line stays as it is"`
}

func (p personScope) addProposeTool(s *server, m *mcp.Server) {
	schema, err := jsonschema.For[personProposeArgs](nil)
	if err != nil {
		panic(fmt.Sprintf("the person propose tool's schema: %v", err))
	}
	schema.AdditionalProperties = nil
	mcp.AddTool(m, &mcp.Tool{Name: "propose", InputSchema: schema, Description: "Propose a change to a saved task, which a person applies or drops. " +
		"Give task, by its name or slug, note and the change: edits, each a dotted key and its whole new value as YAML, or remove, such as " + editsExample + "; " +
		"give text, never with edits, only to rewrite the whole saved task. The answer gives the address to pass to the person. At most 1 MiB in all."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in personProposeArgs) (*mcp.CallToolResult, any, error) {
			return p.propose(p.in(ctx), s, in)
		})
}

func (p personScope) propose(ctx context.Context, s *server, in personProposeArgs) (*mcp.CallToolResult, any, error) {
	change := proposeArgs{Why: in.Note, Text: in.Text, Edits: in.Edits}
	_, size := change.parts()
	switch {
	case in.Text != nil && len(in.Edits) > 0:
		return toolRefusal(editsOrText), nil, nil
	case in.Text == nil && len(in.Edits) == 0:
		return toolRefusal(noChange[targetTaskSpec]), nil, nil
	case strings.TrimSpace(in.Note) == "":
		return toolRefusal("a proposal needs its note: the title line, then the reason\n"), nil, nil
	case size > maxProposal:
		return toolRefusal("a proposal holds at most 1 MiB, and this one holds more\n"), nil, nil
	}
	file, refusal, err := s.savedTaskFile(ctx, in.Task)
	if refusal != "" || err != nil {
		return toolRefusal(refusal), nil, err
	}
	name := domain.SavedName(file)
	ask := domain.Ask{Key: proposalKey(struct {
		By domain.Person
		personProposeArgs
	}{p.person, in}), Kind: domain.AskPropose, Text: in.Note, From: p.person}
	ask.Spec, ask.SpecEdits = change.specChange()
	ask.Spec.File = file
	got, err := s.deps.Asks.ProposeSavedTask(ctx, ask)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	at := fmt.Sprintf("/inbox?item=ask-%d", got.ID)
	return toolText(fmt.Sprintf("Proposed a change to saved task %s over v%d. A person applies or drops it at %s\n", name, got.Spec.Base, strings.TrimRight(s.cfg.PublicURL, "/")+at)), nil, nil
}
