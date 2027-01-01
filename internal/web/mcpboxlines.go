package web

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// proposeBox changes the lines of the Box this task works in as ask.Spec says, or with none reads them.
func (t taskScope) proposeBox(ctx context.Context, s *server, ask domain.Ask) (*mcp.CallToolResult, any, error) {
	got, err := s.deps.Asks.ProposeBox(ctx, t.task, t.token, ask)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	noun := domain.DocNounOf(domain.BoxSpecDir)
	switch {
	case ask.Spec == nil:
		text := got.Text
		if text == "" {
			return toolText(fmt.Sprintf("v%d of %s follows. They are empty; lines look like this:\n```yaml\n%s```\nTo change it, call propose again with why, target box and %s.\n", got.Version, noun, domain.BoxLinesExample, editsHint("permissions.hosts"))), nil, nil
		}
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return toolText(fmt.Sprintf("v%d of %s follows. It takes hosts and GitHub access under permissions, written as a saved task writes them. To change it, call propose again with why, target box and %s.\n```yaml\n%s```\n", got.Version, noun, editsHint("permissions.hosts"), text)), nil, nil
	case got.Saved:
		return toolText(fmt.Sprintf("Took effect: v%d of %s is saved. It gives no more access, so no person applies it.\n", got.Version, noun)), nil, nil
	case got.Ask.ID == 0:
		return toolText(fmt.Sprintf("Nothing changed: the proposed lines are the same as v%d of %s.\n", got.Version, noun)), nil, nil
	case !got.Ask.Open():
		return toolText(proposedBefore(got.Ask)), nil, nil
	}
	return toolText(fmt.Sprintf("Proposed a change to %s over v%d. It gives more access, so only the Box's maker applies or drops it, on the task page or, when the task has a Slack thread, on its card there; "+
		"the decision arrives as a message that starts %q. End your turn to wait for it, or carry on with work that does not need it.\n", noun, got.Version, domain.AnswerPrefix(got.Ask.ID))), nil, nil
}
