package web

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type savedStartArgs struct {
	Spec    string            `json:"spec" jsonschema:"the saved task's name, from saved_task_list"`
	Input   string            `json:"input,omitempty" jsonschema:"a pull request link for a saved task started by a pull request, else a repository such as example-org/shop-web"`
	Inputs  map[string]string `json:"inputs,omitempty" jsonschema:"the saved task's inputs by name, as text"`
	Harness string            `json:"harness,omitempty" jsonschema:"the agent to run, such as claude; left out, the saved task's own"`
	HomeRef string            `json:"home_ref,omitempty" jsonschema:"the ref of the organisation home to read the saved task at; left out, the newest"`
}

// addRunTools gives a person's own agent the Run button of the saved tasks page and its list.
func (p personScope) addRunTools(s *server, m *mcp.Server) {
	if s.deps.Specs != nil && s.deps.Repos != nil {
		mcp.AddTool(m, &mcp.Tool{Name: "saved_task_list", Description: "List the saved tasks the Run button starts, one per line: its name, then each input as " +
			"name with required, default and one of when it has them."},
			func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return p.savedList(p.in(ctx), s)
			})
	}
	if s.deps.Specs != nil {
		p.addSavedReadTool(s, m)
	}
	if s.deps.Run != nil {
		mcp.AddTool(m, &mcp.Tool{Name: "saved_task_start", Description: "Start a saved task by hand, with the checks and refusals of its Run button. " +
			"A refusal for inputs names the ones it declares. The answer gives the task's number and page."},
			func(ctx context.Context, _ *mcp.CallToolRequest, in savedStartArgs) (*mcp.CallToolResult, any, error) {
				return p.savedStart(p.in(ctx), s, in)
			})
	}
}

func (p personScope) savedList(ctx context.Context, s *server) (*mcp.CallToolResult, any, error) {
	entries, err := s.listedSpecs(ctx)
	if err != nil {
		return nil, nil, err
	}
	var b strings.Builder
	for _, e := range entries {
		if !e.runnable() {
			continue
		}
		b.WriteString(oneLine(e.Name))
		for _, in := range e.Spec.DispatchInputs() {
			b.WriteString("\t" + inputWords(in))
		}
		b.WriteByte('\n')
	}
	if b.Len() == 0 {
		return toolText("no saved tasks to start\n"), nil, nil
	}
	return toolText(b.String()), nil, nil
}

// inputWords is a declared input as a list shows it: its name, then what a start needs to know of it in brackets.
func inputWords(in domain.Input) string {
	var facts []string
	if in.Required {
		facts = append(facts, "required")
	}
	if in.Default != nil {
		facts = append(facts, fmt.Sprintf("default %q", oneLine(*in.Default)))
	}
	if len(in.Options) > 0 {
		opts := make([]string, len(in.Options))
		for i, o := range in.Options {
			opts[i] = oneLine(o)
		}
		facts = append(facts, "one of "+strings.Join(opts, " | "))
	}
	if len(facts) == 0 {
		return oneLine(in.Name)
	}
	return oneLine(in.Name) + " (" + strings.Join(facts, ", ") + ")"
}

func (p personScope) savedStart(ctx context.Context, s *server, in savedStartArgs) (*mcp.CallToolResult, any, error) {
	on := domain.RunOn{Harness: strings.TrimSpace(in.Harness), HomeRef: in.HomeRef, Inputs: in.Inputs}
	out, err := s.deps.Run.RunWith(ctx, strings.TrimSpace(in.Spec), in.Input, on, p.person, p.sight)
	if msg, status := runRefusal(err); status != 0 {
		return toolRefusal(msg + "\n"), nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("start the saved task %s: %w", in.Spec, err)
	}
	return toolText(fmt.Sprintf("task %s is %s on %s: %s\n", out.Task.ID, out.Task.State, out.Task.Repo.Path, s.taskURL(out.Task.ID))), nil, nil
}
