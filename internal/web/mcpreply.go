package web

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// Replies answers, where they wrote, the people who mentioned moor on a pull request a task opened or in its Slack thread.
type Replies interface {
	Reply(ctx context.Context, id domain.TaskID, text string) (string, error)
}

type replyArgs struct {
	Text string `json:"text" jsonschema:"your answer, in Markdown; the pull request may be public, and everyone in a Slack channel reads it"`
}

const replyDescription = "Answer the person who mentioned moor, in a GitHub comment on the pull request this task opened or in a Slack thread. " +
	"Your text is posted once, under their newest message: on GitHub in its thread for a comment on a line of code, else as a comment that links it, " +
	"and on Slack as a reply in their thread, cut at 12000 characters with a link to the rest. " +
	"Links to the outputs you published since follow it. Call it before you end your turn; without it, moor posts only those links. " +
	"In a task that runs in a Slack thread, every turn gets one answer there, whoever began it: a line typed in moor or an ask's answer too, " +
	"posted at the thread's root, with the typed line quoted above it. A second call in one turn is refused. " +
	"There, without a call, moor posts your last message of the turn and those links. " +
	"In a Slack thread: Everyone in the channel reads this. Link outputs; do not paste code or secrets from a private repository."

func (t taskScope) addReply(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "reply", Description: replyDescription},
		func(ctx context.Context, _ *mcp.CallToolRequest, in replyArgs) (*mcp.CallToolResult, any, error) {
			if strings.TrimSpace(in.Text) == "" {
				return toolRefusal("a reply needs its text\n"), nil, nil
			}
			said, err := s.deps.Replies.Reply(ctx, t.task, in.Text)
			if refused, ok := errors.AsType[conversation.Refusal](err); ok {
				return toolRefusal(string(refused) + "\n"), nil, nil
			}
			if err != nil {
				return nil, nil, fmt.Errorf("reply: %w", err)
			}
			return toolText(said), nil, nil
		})
}
