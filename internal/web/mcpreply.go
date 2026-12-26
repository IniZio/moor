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

// Replies answers, where they wrote, the people who mentioned the GitHub App on a pull request a task opened.
type Replies interface {
	Reply(ctx context.Context, id domain.TaskID, text string) (string, error)
}

type replyArgs struct {
	Text string `json:"text" jsonschema:"your answer, in GitHub Markdown; the pull request may be public"`
}

const replyDescription = "Answer the person who mentioned the GitHub App in a comment on the pull request this task opened. " +
	"Your text is posted once, under their newest comment: in its thread for a comment on a line of code, else as a comment that links it, " +
	"followed by links to the outputs you published since. Call it before you end your turn; without it, moor posts only those links."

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
