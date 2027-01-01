package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/url"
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
	addTools(ctx context.Context, s *server, m *mcp.Server)
}

// taskScope is a task's desk: its tools act on that one task.
type taskScope struct {
	task  domain.TaskID
	token string
}

// refusedRows bounds the refused tool's answer; the Run page lists every row.
const refusedRows = 100

func (t taskScope) addTools(ctx context.Context, s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "refused", Description: "List every request moor refused in this task so far, one per line: " +
		"host:port, method and path, reason, count, last time, and the resource and the grant it lacks, separated by tabs."},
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
	if s.deps.Results != nil && s.deps.Terms != nil && s.deps.FileResults {
		t.addPublish(ctx, s, m)
	}
	if s.deps.Asks != nil {
		t.addPropose(s, m)
		t.addAsk(s, m)
	}
	if s.deps.Forge != nil {
		t.addForgeClone(s, m)
	}
	if s.deps.Replies != nil {
		t.addReply(s, m)
	}
	if s.deps.NamedTasks != nil {
		t.addTaskNames(s, m)
	}
	if s.deps.TaskStarts != nil {
		t.addTaskStart(s, m)
		t.addTaskWait(s, m)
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
		fmt.Fprintf(&b, "%s:%d\t%s\t%s\t%d\t%s\t%s\t%s\n", r.Host, r.Port, request, r.ReasonText(), r.Count, r.LastAt.UTC().Format(time.RFC3339), r.Resource, r.Grant)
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
	if s.deps.TaskTokens != nil && s.deps.Blocked != nil {
		r.Handle("/internal/tasks/{id}/mcp", s.mcpHandler(s.taskBearer, nil))
		r.With(s.replica).Post("/internal/tools/{id}", s.local(s.toolsHere))
	}
	if s.deps.SignIn != nil || s.deps.Services != nil {
		r.Handle(mcpPath, s.mcpHandler(s.personBearer, s.mcpOAuth(r)))
	}
}

// listedKey holds whether a request's tools/list was answered, so its runner hears of it once the answer is out.
type listedKey struct{}

// noteListing records a tools/list the server answered.
func noteListing(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if at, ok := ctx.Value(listedKey{}).(*bool); ok && method == "tools/list" && err == nil {
			*at = true
		}
		return res, err
	}
}

// toolsListed tells the task's runner that launch listed the tools, through the replica holding its link; a lost one
// leaves the prompt to its deadline.
func (s *server) toolsListed(ctx context.Context, id domain.TaskID, launch string) {
	path := "/internal/tools/" + string(id)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, path+"?"+url.Values{"launch": {launch}}.Encode(), http.NoBody)
	w := &discarded{header: http.Header{}}
	if err == nil {
		err = s.toLink(w, r, id, path, s.toolsHere)
	}
	if err != nil || w.status >= http.StatusMultipleChoices {
		slog.Warn("the runner did not hear the tools were listed", "task", id, "status", w.status, "err", err)
	}
}

func (s *server) toolsHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	if err := s.deps.Terms.ToolsListed(r.Context(), id, r.URL.Query().Get("launch")); err != nil {
		s.termError(w, r, id, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type discarded struct {
	header http.Header
	status int
}

func (d *discarded) Header() http.Header { return d.header }

func (d *discarded) Write(b []byte) (int, error) {
	d.WriteHeader(http.StatusOK)
	return len(b), nil
}

func (d *discarded) WriteHeader(status int) {
	if d.status == 0 {
		d.status = status
	}
}

// mcpHandler serves the tools of the scope verify finds for a request's bearer. verify answers auth.ErrInvalidToken
// for a bearer that is not valid, which is 401, and any other error is a 500 that logs the cause and shows none. Answers stream, so a long call's progress
// reaches the desk before its result. opts, which may be nil, tell a refused caller where to sign in.
func (s *server) mcpHandler(verify func(r *http.Request, token string) (mcpScope, error), opts *auth.RequireBearerTokenOptions) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		m := mcp.NewServer(&mcp.Implementation{Name: "moor"}, nil)
		auth.TokenInfoFromContext(r.Context()).Extra["scope"].(mcpScope).addTools(r.Context(), s, m)
		m.AddReceivingMiddleware(noteListing)
		return m
	}, &mcp.StreamableHTTPOptions{Stateless: true, StreamKeepAlive: keepAliveEvery, MaxRequestBodyBytes: maxBody})
	bearer := auth.RequireBearerToken(func(_ context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		scope, err := verify(r, token)
		if err != nil && !errors.Is(err, auth.ErrInvalidToken) {
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			return nil, errMCPServer
		}
		if err != nil {
			return nil, err
		}
		return &auth.TokenInfo{Expiration: time.Now().Add(time.Minute), Extra: map[string]any{"scope": scope}}, nil
	}, opts)(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var listed bool
		bearer.ServeHTTP(windowedWriter{w, http.NewResponseController(w)}, r.WithContext(context.WithValue(r.Context(), listedKey{}, &listed)))
		if id, launch := domain.TaskID(chi.URLParam(r, "id")), r.URL.Query().Get("launch"); listed && id != "" {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), mcpWriteWindow)
			go func() {
				defer cancel()
				s.toolsListed(ctx, id, launch)
			}()
		}
	})
}

var errMCPServer = errors.New(msgServerError)

// mcpWriteWindow is how long one write of an MCP answer may take. An answer streams as long as its call runs, and a
// subscriptions/listen stream as long as the desk's session, so each write gets its own deadline in place of the
// server's one for the whole request. The SDK writes a keep-alive every keepAliveEvery, so a desk that stops reading
// is cut at most keepAliveEvery plus this window after its last read.
const mcpWriteWindow = 30 * time.Second

// windowedWriter moves the write deadline to mcpWriteWindow from now before each write and flush.
type windowedWriter struct {
	http.ResponseWriter
	rc *http.ResponseController
}

func (w windowedWriter) Write(p []byte) (int, error) {
	if err := w.extend(); err != nil {
		return 0, err
	}
	n, err := w.ResponseWriter.Write(p)
	if err != nil {
		return n, fmt.Errorf("write the MCP answer: %w", err)
	}
	return n, nil
}

func (w windowedWriter) FlushError() error {
	if err := w.extend(); err != nil {
		return err
	}
	if err := w.rc.Flush(); err != nil {
		return fmt.Errorf("flush the MCP answer: %w", err)
	}
	return nil
}

func (w windowedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w windowedWriter) extend() error {
	if err := w.rc.SetWriteDeadline(time.Now().Add(mcpWriteWindow)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("move the write deadline: %w", err)
	}
	return nil
}

func (s *server) taskBearer(r *http.Request, token string) (mcpScope, error) {
	id := domain.TaskID(chi.URLParam(r, "id"))
	if !s.deps.TaskTokens.VerifyTask(id, token) {
		return nil, auth.ErrInvalidToken
	}
	return taskScope{task: id, token: token}, nil
}
