package web

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

type heardReplies struct {
	tasks []domain.TaskID
	texts []string
	said  string
	err   error
}

func (h *heardReplies) Reply(_ context.Context, id domain.TaskID, text string) (string, error) {
	h.tasks, h.texts = append(h.tasks, id), append(h.texts, text)
	return h.said, h.err
}

func replyPortal(t *testing.T, r Replies) *mcp.ClientSession {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}, Replies: r,
	})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := desk(t, timedServer(t, h), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func TestTheReplyToolPostsTheAgentsTextForItsOwnTaskAndSaysHowItWent(t *testing.T) {
	r := &heardReplies{said: "Posted on GitHub: https://github.com/example-org/shop-web/pull/90#issuecomment-9\n"}
	cs := replyPortal(t, r)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var desc string
	for _, tool := range tools.Tools {
		if tool.Name == "reply" {
			desc = tool.Description
		}
	}
	if desc != replyDescription {
		t.Errorf("the reply tool's description %q", desc)
	}
	text, isErr := textOf(t, cs, &mcp.CallToolParams{Name: "reply", Arguments: map[string]any{"text": "Added. The change is pushed."}})
	if isErr || text != r.said || len(r.tasks) != 1 || r.tasks[0] != "7" || r.texts[0] != "Added. The change is pushed." {
		t.Errorf("text %q, error %v, calls %v %q", text, isErr, r.tasks, r.texts)
	}
	if text, isErr := textOf(t, cs, &mcp.CallToolParams{Name: "reply", Arguments: map[string]any{"text": "  "}}); !isErr || text != "a reply needs its text\n" || len(r.tasks) != 1 {
		t.Errorf("an empty reply: %q, error %v, %d calls", text, isErr, len(r.tasks))
	}
}

func TestTheReplyToolGivesARefusalAsAnErrorTheAgentReads(t *testing.T) {
	r := &heardReplies{err: conversation.Refusal(conversation.NoMention)}
	text, isErr := textOf(t, replyPortal(t, r), &mcp.CallToolParams{Name: "reply", Arguments: map[string]any{"text": "Added."}})
	if !isErr || text != conversation.NoMention+"\n" {
		t.Errorf("text %q, error %v", text, isErr)
	}
}

func TestATaskScopeWithNoRepliesHasNoReplyTool(t *testing.T) {
	cs := replyPortal(t, nil)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "reply" {
			t.Error("the reply tool is offered with no replies to post it")
		}
	}
}
