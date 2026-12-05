package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// TaskTokens checks the bearer a task's desk sends: a token only the task's own task scope holds.
type TaskTokens interface {
	VerifyTask(id domain.TaskID, token string) bool
}

// mcpScope is whom a bearer speaks for. A scope registers its own tools, so a token sees no tool of another scope.
type mcpScope interface {
	addTools(s *server, m *mcp.Server)
}

// taskScope is a task's desk: its tools act on that one task.
type taskScope struct{ task domain.TaskID }

// refusedRows bounds the refused tool's answer; the Run page lists every row.
const refusedRows = 100

func (t taskScope) addTools(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "refused", Description: "List every request moor refused in this task so far, one per line: " +
		"host:port, method and path, reason, count and last time, separated by tabs."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			list, err := s.deps.Blocked.BlockedRequests(ctx, t.task)
			if err != nil {
				return nil, nil, fmt.Errorf("read the refused requests: %w", err)
			}
			return toolText(refusedText(list)), nil, nil
		})
	if s.deps.Boxes != nil {
		t.addBoxTools(s, m)
	}
}

// refusedText is the list as the agent reads it, each row with the reason in the words the Run page uses.
func refusedText(list []domain.BlockedRequest) string {
	if len(list) == 0 {
		return "no refused requests so far\n"
	}
	var b strings.Builder
	for _, r := range list[:min(len(list), refusedRows)] {
		request := string(r.Method)
		if r.Path != "" {
			request += " " + r.Path
		}
		fmt.Fprintf(&b, "%s:%d\t%s\t%s\t%d\t%s\n", r.Host, r.Port, request, r.ReasonText(), r.Count, r.LastAt.UTC().Format(time.RFC3339))
	}
	if more := len(list) - refusedRows; more > 0 {
		fmt.Fprintf(&b, "and %d more refused requests: the task's Run page lists every one\n", more)
	}
	return b.String()
}

func toolText(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// toolRefusal is a tool's answer when moor refuses the call: the four lines as text marked as an error, since a model
// reads only a result's text.
func toolRefusal(lines string) *mcp.CallToolResult {
	r := toolText(lines)
	r.IsError = true
	return r
}

// mcpRoutes serve the portal's MCP server. Each request carries its bearer, and no session outlives a request, so
// any portal replica answers any call.
func (s *server) mcpRoutes(r chi.Router) {
	if s.deps.TaskTokens == nil || s.deps.Blocked == nil {
		return
	}
	r.Handle("/internal/tasks/{id}/mcp", s.mcpHandler(s.taskBearer))
}

// mcpHandler serves the tools of the scope verify finds for a request's bearer, and 401 when it finds none. Answers
// stream, so a long call's progress reaches the desk before its result.
func (s *server) mcpHandler(verify func(r *http.Request, token string) (mcpScope, bool)) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		m := mcp.NewServer(&mcp.Implementation{Name: "moor"}, nil)
		auth.TokenInfoFromContext(r.Context()).Extra["scope"].(mcpScope).addTools(s, m)
		return m
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	return auth.RequireBearerToken(func(_ context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		scope, ok := verify(r, token)
		if !ok {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{Expiration: time.Now().Add(time.Minute), Extra: map[string]any{"scope": scope}}, nil
	}, nil)(h)
}

func (s *server) taskBearer(r *http.Request, token string) (mcpScope, bool) {
	id := domain.TaskID(chi.URLParam(r, "id"))
	return taskScope{task: id}, s.deps.TaskTokens.VerifyTask(id, token)
}
