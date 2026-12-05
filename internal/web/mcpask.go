package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type proposedFile struct {
	Path string `json:"path" jsonschema:"the file's path from the root of the home, with no leading slash and no .."`
	Text string `json:"text" jsonschema:"the whole new text of the file"`
}

type proposeArgs struct {
	Why      string         `json:"why,omitempty" jsonschema:"the title line, then why the change is worth making"`
	Files    []proposedFile `json:"files,omitempty" jsonschema:"files of the team home to add or replace, whole"`
	RepoSpec *string        `json:"repo_spec,omitempty" jsonschema:"the whole new spec of this task's repository, with your change; call propose with no arguments to see the current one and its keys"`
}

// addPropose is the task's one way to propose a change. It is a second front on the use case the desk's ask route
// serves, so a proposal meets the same rules whichever way it comes.
func (t taskScope) addPropose(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "propose", Description: "Propose a change a person applies or drops; it never waits, so carry on with the task. " +
		"Give why and files to change the team home: each file whole, by its path from the home's root; moor opens a pull request. " +
		"Give why and repo_spec to change this task's repository spec: its whole new text. " +
		"Give neither to read the repository spec as it stands, then propose a whole new one. At most 1 MiB in all."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in proposeArgs) (*mcp.CallToolResult, any, error) {
			return t.propose(ctx, s, in)
		})
}

func (t taskScope) propose(ctx context.Context, s *server, in proposeArgs) (*mcp.CallToolResult, any, error) {
	var files []domain.ProposedFile
	size := len(in.Why)
	for _, f := range in.Files {
		files = append(files, domain.ProposedFile{Path: f.Path, Text: f.Text})
		size += len(f.Path) + len(f.Text)
	}
	if in.RepoSpec != nil {
		size += len(*in.RepoSpec)
	}
	switch {
	case len(files) > 0 && in.RepoSpec != nil:
		return toolRefusal("give files or repo_spec, not both\n"), nil, nil
	case len(files) == 0 && in.RepoSpec == nil:
		return t.readSpec(ctx, s)
	case strings.TrimSpace(in.Why) == "":
		return toolRefusal("a proposal needs its why: the title line, then the reason\n"), nil, nil
	case size > maxProposal:
		return toolRefusal("a proposal holds at most 1 MiB, and this one holds more\n"), nil, nil
	case in.RepoSpec == nil && !cleanProposal(files):
		return toolRefusal(proposalNeedsFiles + "\n"), nil, nil
	}
	ask := domain.Ask{Key: proposalKey(in), Kind: domain.AskPropose, Text: in.Why}
	if in.RepoSpec != nil {
		ask.Spec = &domain.SpecChange{Text: *in.RepoSpec}
	}
	got, err := s.deps.Asks.Propose(ctx, t.task, t.token, ask, files)
	if res, err := proposalRefusal(err); res != nil || err != nil {
		return res, nil, err
	}
	if got.Spec != nil {
		return toolText(fmt.Sprintf("Proposed a repository spec change over v%d. A person applies or drops it on the task page; carry on with the task.\n", got.Spec.Base)), nil, nil
	}
	return toolText(fmt.Sprintf("Proposed %s on branch %s. A person merges or drops it there; carry on with the task.\n", got.Change, got.Branch)), nil, nil
}

func (t taskScope) readSpec(ctx context.Context, s *server) (*mcp.CallToolResult, any, error) {
	v, err := s.deps.Asks.RepoSpec(ctx, t.task, t.token)
	if res, err := proposalRefusal(err); res != nil || err != nil {
		return res, nil, err
	}
	var keys strings.Builder
	for _, k := range domain.RepoSpecKeys() {
		fmt.Fprintf(&keys, "%s: %s\n", k.Name, k.Form)
	}
	text := v.Text
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return toolText(fmt.Sprintf("repository spec v%d follows. Write it whole with your change in repo_spec, with why, and call propose again.\n---\n%s---\nThe keys of a repository spec, each optional:\n%s", v.N, text, keys.String())), nil, nil
}

// proposalRefusal is the tool's answer to a refusal of the use case, and the error of a failure; both are nil for none.
func proposalRefusal(err error) (*mcp.CallToolResult, error) {
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, domain.ErrRefused):
		return toolRefusal(strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ") + "\n"), nil
	case errors.Is(err, domain.ErrBadToken):
		return toolRefusal("this tool takes the task's own token\n"), nil
	}
	return nil, fmt.Errorf("propose: %w", err)
}

// proposalKey is the same for the same proposal, so a call repeated finds its ask again.
func proposalKey(in proposeArgs) string {
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}
