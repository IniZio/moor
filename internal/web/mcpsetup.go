package web

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// proposeHeld proposes the keyed edits of the call as a change to the settings of the repository it names, which this
// thread holds through its link. Whether the repository is held, and every key is one a thread changes, is the
// portal's to say.
func (t taskScope) proposeHeld(ctx context.Context, s *server, call proposeCall) (*mcp.CallToolResult, any, error) {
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
		return s.deps.Asks.ProposeHeld(ctx, t.task, t.token, ask, call.Repository)
	})
}

// readHeld answers a call that names a repository alone with its settings, the keys a thread changes there and how.
func (t taskScope) readHeld(ctx context.Context, s *server, name string) (*mcp.CallToolResult, any, error) {
	text, err := s.deps.Asks.ReadHeld(ctx, t.task, t.token, name)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	var keys strings.Builder
	for _, k := range domain.RepoSpecKeys() {
		if _, own := domain.OwnDoor(k.Name); !own {
			fmt.Fprintf(&keys, "%s: %s\n", k.Name, k.Form)
		}
	}
	return toolText(text + "\nTo change a key, call propose again with repository, why and " + heldEdits + ". The keys a thread changes there, each optional:\n" + keys.String() + ChannelReadsThis + "\n"), nil, nil
}

// heldEdits is how the read of a held repository's settings says to change them.
const heldEdits = `edits, such as edits: [{"key": "setup", "value": "make setup"}]`
