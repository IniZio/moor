package web

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// proposeSetup proposes the keyed edits of the call as a change to the settings of the repository it names, which this
// thread holds through its link. Whether the repository is held, and every key is the setup, is the portal's to say.
func (t taskScope) proposeSetup(ctx context.Context, s *server, call proposeCall) (*mcp.CallToolResult, any, error) {
	in := call.proposeArgs
	switch _, size := in.parts(); {
	case strings.TrimSpace(in.Why) == "":
		return toolRefusal("a proposal needs its why: the title line, then the reason\n"), nil, nil
	case size > maxProposal:
		return toolRefusal(tooBig), nil, nil
	}
	in.Target = targetRepoSpec
	ask := domain.Ask{Key: proposalKey(call), Kind: domain.AskPropose, Text: in.Why}
	ask.Spec, ask.SpecEdits = in.specChange()
	return t.proposeDoc(ctx, s, in, ask, func(ask domain.Ask) (domain.Ask, error) {
		return s.deps.Asks.ProposeSetup(ctx, t.task, t.token, ask, call.Repository)
	})
}

// readSetup answers a call that names a repository alone with its setup section and how to change it.
func (t taskScope) readSetup(ctx context.Context, s *server, name string) (*mcp.CallToolResult, any, error) {
	text, err := s.deps.Asks.ReadSetup(ctx, t.task, t.token, name)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	return toolText(text + "\nTo change it, call propose again with repository, why and " + setupEdits + ". It is the one key a thread changes there.\n" + ChannelReadsThis + "\n"), nil, nil
}

// setupEdits is how the read of a setup says to change it.
const setupEdits = `edits, such as edits: [{"key": "setup", "value": "make setup"}]`
