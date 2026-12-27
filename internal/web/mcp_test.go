package web

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

func TestARefusingToolGivesTheModelTheFourLinesAsAnError(t *testing.T) {
	lines := domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: "acme/private"}, "pr-evidence", "git clone", "https://github.com/acme/private.git", false)
	srv := mcp.NewServer(&mcp.Implementation{Name: "moor"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "forge_clone"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return toolRefusal(lines), nil, nil
	})
	ctx := context.Background()
	client, server := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, server, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agent"}, nil).Connect(ctx, client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "forge_clone"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || len(res.Content) != 1 || res.StructuredContent != nil {
		t.Fatalf("error %v, %d parts, structured %v", res.IsError, len(res.Content), res.StructuredContent)
	}
	if text, ok := res.Content[0].(*mcp.TextContent); !ok || text.Text != lines {
		t.Errorf("the model reads %#v, want:\n%s", res.Content[0], lines)
	}
}
