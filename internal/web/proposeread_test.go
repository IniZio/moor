package web

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// An agent refused another repository learns from the propose tool to ask for read in the repository settings first,
// and for permissions.forge on the task only to push or write there.
func TestTheProposeToolSendsAReadOfAnotherRepositoryToTheRepositorySettingsFirst(t *testing.T) {
	cs, err := desk(t, proposePortal(t, newProposals()), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "propose" })
	if i < 0 {
		t.Fatal("no propose tool")
	}
	desc := list.Tools[i].Description
	read, forge := strings.Index(desc, "To read another repository, add it to read in repo_spec"), strings.Index(desc, "propose permissions.forge in task_spec only to push or write there")
	if read < 0 || forge < read {
		t.Errorf("the propose tool does not lead a read of another repository with repo_spec:\n%s", desc)
	}
}
