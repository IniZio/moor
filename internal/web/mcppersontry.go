package web

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// tryStartArgs are the fields of the Try page's form, under its names, and a key.
type tryStartArgs struct {
	Spec        string            `json:"spec" jsonschema:"the saved task to try, by name"`
	Cases       []string          `json:"cases" jsonschema:"what to run it on, one run per case and arm: a repository such as example-org/shop-web, or a pull request link"`
	SpecVersion int               `json:"spec_version,omitempty" jsonschema:"the saved version to try as the candidate; give this or spec_text"`
	SpecText    string            `json:"spec_text,omitempty" jsonschema:"an unsaved draft of the saved task to try as the candidate; give this or spec_version"`
	BaseVersion int               `json:"base_version,omitempty" jsonschema:"the saved version to compare against; left out, the live one"`
	HomeRef     string            `json:"home_ref,omitempty" jsonschema:"the ref of the organisation home the candidate runs at: give it alone to try the home, or with spec_version or spec_text to try that saved task at that ref"`
	BaseRef     string            `json:"base_ref,omitempty" jsonschema:"with home_ref: the ref the baseline runs at; left out, the newest home"`
	Runs        int               `json:"runs,omitempty" jsonschema:"how many times each case runs per arm, 1 to 5; left out, 1"`
	Inputs      map[string]string `json:"inputs,omitempty" jsonschema:"the saved task's inputs by name, as text; both arms get the same values, and an input a saved task requires and gives no default must be here"`
	Key         string            `json:"key,omitempty" jsonschema:"your own name for this start: the same key with the same arguments gives the Try it made, however often you send it"`
}

// addTryTools gives a person's own agent the Try page's button, when the portal keeps Tries.
func (p personScope) addTryTools(s *server, m *mcp.Server) {
	if s.deps.HomeTries == nil {
		return
	}
	p.addTryRead(s, m)
	mcp.AddTool(m, &mcp.Tool{Name: "try_start", Description: "Start a Try of a saved task: the candidate against the baseline, on the same cases and the same " +
		"default-branch commits, with the checks and refusals of the Try page. The candidate changes the saved task (spec_version or spec_text), " +
		"the organisation home (home_ref), or both. The baseline is the live saved task (or base_version) with the home at base_ref or, when that is left out, the newest home. The answer gives the Try's number, each arm's task and where to read the comparison. " +
		"Give a key to send the start again after a failure without a second Try."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in tryStartArgs) (*mcp.CallToolResult, any, error) {
			return p.tryStart(p.in(ctx), s, in)
		})
}

func (p personScope) tryStart(ctx context.Context, s *server, in tryStartArgs) (*mcp.CallToolResult, any, error) {
	if !validKey(in.Key) {
		return toolRefusal(msgBadKey + "\n"), nil, nil
	}
	start := tryStartOf(in.Spec, in.Cases, domain.TryFields{HomeRef: in.HomeRef, BaseRef: in.BaseRef, SpecText: in.SpecText, SpecVersion: in.SpecVersion, BaseVersion: in.BaseVersion}, in.Runs, in.Inputs)
	start.Key = strings.TrimSpace(in.Key)
	id, err := s.deps.HomeTries.StartTry(ctx, start, p.person, p.sight)
	if id == 0 {
		return tryToolRefusal(err)
	}
	kept, loadErr := s.deps.HomeTries.LoadTry(ctx, id)
	if loadErr != nil {
		return nil, nil, fmt.Errorf("read try %d: %w", id, loadErr)
	}
	text := s.tryStartedText(kept)
	if err != nil {
		text += "not every task started: " + oneLine(conversation.Words(ctx, err, tryCutShort, "try start cut short", "try", id)) + "\n"
	}
	return toolText(text), nil, nil
}

// tryToolRefusal says why a Try did not start as the page does, led by the argument at fault when one is.
func tryToolRefusal(err error) (*mcp.CallToolResult, any, error) {
	var bad *domain.BadTryError
	if errors.As(err, &bad) && bad.Arg != "" {
		return toolRefusal(bad.Arg + ": " + bad.Why + "\n"), nil, nil
	}
	if msg, status := tryRefusal(err); status != 0 {
		return toolRefusal(msg + "\n"), nil, nil
	}
	return nil, nil, fmt.Errorf("start a try: %w", err)
}

// tryStartedText is a started Try as a person needs it next: its number, what its arms differ in, each task and the
// address of its comparison.
func (s *server) tryStartedText(t domain.HomeTry) string {
	n := strconv.FormatInt(int64(t.ID), 10)
	var b strings.Builder
	fmt.Fprintf(&b, "try %s started on %s: %s\n", n, oneLine(t.Spec), oneLine(tryHead(t.Change)))
	for _, tt := range t.Tasks {
		fmt.Fprintf(&b, "%s\t%s\ttask %s\n", tt.Arm, oneLine(tt.Case), tt.Task)
	}
	fmt.Fprintf(&b, "read the comparison: %s/tries/%s\n", strings.TrimRight(s.cfg.PublicURL, "/"), n)
	return b.String()
}
