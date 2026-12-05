package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type boxArgs struct {
	Name string `json:"name" jsonschema:"the Box's name, a lower-case letter then up to 19 of a-z, 0-9 and -"`
}

// addBoxTools are the task's Box verbs. Each answers with the routes' own functions, so a tool and the desk's box
// command meet the same rules.
func (t taskScope) addBoxTools(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_list", Description: "List this task's Boxes, one per line: name and state."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			if why, err := s.boxRefusal(ctx, t.task); why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			boxes, err := s.deps.Boxes.BoxesOf(ctx, t.task)
			if err != nil {
				return nil, nil, fmt.Errorf("list the Boxes: %w", err)
			}
			return toolText(boxLines(boxes)), nil, nil
		})
	mcp.AddTool(m, &mcp.Tool{Name: "box_stop", Description: "Stop one of this task's Boxes. It keeps its files; box_start starts it again."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxArgs) (*mcp.CallToolResult, any, error) {
			name, why, err := s.liveBox(ctx, t.task, in.Name)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			if _, why := s.atLink(ctx, t.task, http.MethodDelete, name, "", s.stopHere); why != "" {
				return toolRefusal(why), nil, nil
			}
			return toolText(string(name) + " stopped\n"), nil, nil
		})
}

func boxLines(boxes []domain.NamedBox) string {
	if len(boxes) == 0 {
		return "this task has no Box yet\n"
	}
	var b strings.Builder
	for _, x := range boxes {
		fmt.Fprintf(&b, "%s %s\n", x.Name, x.State)
	}
	return b.String()
}

// boxRefusal is why the task's Boxes take no call, in the words its terminal uses, and empty while it runs.
func (s *server) boxRefusal(ctx context.Context, id domain.TaskID) (string, error) {
	t, err := s.deps.Tasks.Load(ctx, id)
	if err != nil {
		return "", fmt.Errorf("read task %s: %w", id, err)
	}
	if t.State == domain.Running {
		return "", nil
	}
	_, why := s.termProblem(ctx, id, fmt.Errorf("the task is %s: %w", t.State, domain.ErrNoSession))
	return why, nil
}

// liveBox reads the name the agent gave, and why the call is refused when its task does not run or the name is bad.
func (s *server) liveBox(ctx context.Context, id domain.TaskID, raw string) (domain.BoxName, string, error) {
	if why, err := s.boxRefusal(ctx, id); why != "" || err != nil {
		return "", why, err
	}
	name, err := domain.ParseBoxName(raw)
	if err != nil {
		return "", err.Error(), nil
	}
	return name, "", nil
}

// atLink asks a Box route's handler where the task's link is, as the desk's own ask goes, waiting out a runner that
// redials and hopping to the replica that holds the link. It gives the answer's body, or why there is none.
func (s *server) atLink(ctx context.Context, id domain.TaskID, method string, name domain.BoxName, query string, here func(http.ResponseWriter, *http.Request, domain.TaskID)) ([]byte, string) {
	path := "/internal/box/" + string(id) + "/" + string(name)
	r := httptest.NewRequestWithContext(ctx, method, path+"?"+query, nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", string(id))
	rc.URLParams.Add("name", string(name))
	r = r.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	w := httptest.NewRecorder()
	s.awaitLink(w, r, id, nil, path, here)
	if w.Code >= 200 && w.Code < 300 {
		return w.Body.Bytes(), ""
	}
	var e struct{ Error string }
	if json.Unmarshal(w.Body.Bytes(), &e) == nil && e.Error != "" {
		return nil, e.Error
	}
	return nil, strings.TrimSpace(string(bytes.TrimSpace(w.Body.Bytes())))
}
