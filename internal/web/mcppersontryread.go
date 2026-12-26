package web

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type tryReadArgs struct {
	Try int64 `json:"try" jsonschema:"the Try's number, from try_start"`
}

// addTryRead gives a person's own agent the Try page's comparison.
func (p personScope) addTryRead(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "try_read", Description: "Read a Try's comparison: its verdict line and, for each case and arm, " +
		"the task, its verdict, steps, tokens and minutes, and how many asks and refused requests it met. A task you do not see is left out."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in tryReadArgs) (*mcp.CallToolResult, any, error) {
			return p.tryRead(p.in(ctx), s, in)
		})
}

func (p personScope) tryRead(ctx context.Context, s *server, in tryReadArgs) (*mcp.CallToolResult, any, error) {
	t, rows, err := s.readTry(ctx, domain.TryID(in.Try))
	if errors.Is(err, domain.ErrNotFound) {
		return toolRefusal(fmt.Sprintf("try %d not found\n", in.Try)), nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read try %d: %w", in.Try, err)
	}
	n := strconv.FormatInt(int64(t.ID), 10)
	kind, cand, base := armLabels(t.Change)
	var b strings.Builder
	fmt.Fprintf(&b, "try %s on %s: %s %s against %s\nruns per case and arm: %d\n", n, oneLine(t.Spec), kind, oneLine(cand), oneLine(base), t.N)
	fmt.Fprintf(&b, "delta: %s\n", domain.TryDelta(rows))
	for _, a := range domain.TryAgreements(rows) {
		fmt.Fprintf(&b, "agreement of %s on %s: %s\n", oneLine(a.Input), a.Arm, a.Totals())
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "%s\t%s\ttask %s\t%s\t%s\t%s\t%s\tasks %d\trefused %d\n", oneLine(r.Case), r.Arm, r.Task, r.Verdict,
			tryFigure("steps", r.Usage != nil, func() int64 { return int64(r.Usage.Steps) }), tryFigure("tokens", r.Usage != nil, func() int64 { return r.Usage.Tokens }),
			tryMinutes(r.Minutes), r.Asks, r.Refusals)
	}
	fmt.Fprintf(&b, "read the comparison: %s/tries/%s\n", strings.TrimRight(s.cfg.PublicURL, "/"), n)
	return toolText(b.String()), nil, nil
}

func tryFigure(what string, known bool, n func() int64) string {
	if !known {
		return what + " unknown"
	}
	return fmt.Sprintf("%s %d", what, n())
}

func tryMinutes(m float64) string {
	if m < 0 {
		return "still running"
	}
	return fmt.Sprintf("%.1f minutes", m)
}
