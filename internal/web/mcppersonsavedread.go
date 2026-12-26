package web

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type savedReadArgs struct {
	Task    string `json:"task" jsonschema:"the saved task, by its name or its slug, such as PR evidence or pr-evidence"`
	Version int    `json:"version,omitempty" jsonschema:"the version to read; left out, the newest, which a proposal changes"`
}

// addSavedReadTool gives a person's own agent the stored text of a saved task, to the callers who may list the saved tasks.
func (p personScope) addSavedReadTool(s *server, m *mcp.Server) {
	if s.deps.TaskSpecs == nil {
		return
	}
	mcp.AddTool(m, &mcp.Tool{Name: "saved_task_read", Description: "Read a saved task's stored text, by its name or slug: the line \"saved task\", its slug and its version, " +
		"then the YAML text exactly as stored, with no cut. Left out, the version is the newest, the one a proposal of it changes."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in savedReadArgs) (*mcp.CallToolResult, any, error) {
			return p.savedRead(p.in(ctx), s, in)
		})
}

func (p personScope) savedRead(ctx context.Context, s *server, in savedReadArgs) (*mcp.CallToolResult, any, error) {
	file, refusal, err := s.savedTaskFile(ctx, in.Task)
	if refusal != "" || err != nil {
		return toolRefusal(refusal), nil, err
	}
	slug := string(domain.SavedName(file))
	newest, err := s.deps.TaskSpecs.Current(ctx, file)
	if err != nil {
		return nil, nil, fmt.Errorf("read saved task %s: %w", slug, err)
	}
	if newest.N == 0 {
		return toolRefusal(fmt.Sprintf("saved task %s has no saved version yet.\n", slug)), nil, nil
	}
	text, n := newest.Text, newest.N
	if in.Version != 0 && in.Version != newest.N {
		n = in.Version
		text, err = s.deps.TaskSpecs.VersionText(ctx, file, n)
		if errors.Is(err, domain.ErrNotFound) {
			return toolRefusal(fmt.Sprintf("saved task %s has no version %d. Its newest is v%d.\n", slug, n, newest.N)), nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read saved task %s v%d: %w", slug, n, err)
		}
	}
	return toolText(fmt.Sprintf("saved task %s v%d:\n", slug, n) + text), nil, nil
}
