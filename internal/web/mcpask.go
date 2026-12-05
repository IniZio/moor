package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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
	TaskSpec *string        `json:"task_spec,omitempty" jsonschema:"the whole new spec of this task, with your change, such as a permissions.forge line a refusal named; call propose with no arguments to see the current one"`
}

// addPropose is the task's one way to propose a change. It is a second front on the use case the desk's ask route
// serves, so a proposal meets the same rules whichever way it comes.
func (t taskScope) addPropose(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "propose", Description: "Propose a change a person applies or drops. " +
		"Give why and files to change the team home: each file whole, by its path from the home's root; moor opens a pull request and you carry on. " +
		"Give why and repo_spec to change this task's repository spec: its whole new text. " +
		"Give why and task_spec to change this task's spec, such as its permissions.forge: its whole new text. " +
		"A spec change's decision arrives later as a message that starts \"moor answer to ask <n>:\"; end your turn to wait for it. " +
		"Give none to read both specs as they stand, then propose a whole new one. At most 1 MiB in all."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in proposeArgs) (*mcp.CallToolResult, any, error) {
			return t.propose(ctx, s, in)
		})
}

func (t taskScope) propose(ctx context.Context, s *server, in proposeArgs) (*mcp.CallToolResult, any, error) {
	files, size, kinds := in.parts()
	switch {
	case kinds > 1:
		return toolRefusal("give one of files, repo_spec or task_spec\n"), nil, nil
	case kinds == 0:
		return t.readSpec(ctx, s)
	case strings.TrimSpace(in.Why) == "":
		return toolRefusal("a proposal needs its why: the title line, then the reason\n"), nil, nil
	case size > maxProposal:
		return toolRefusal("a proposal holds at most 1 MiB, and this one holds more\n"), nil, nil
	case len(files) > 0 && !cleanProposal(files):
		return toolRefusal(proposalNeedsFiles + "\n"), nil, nil
	}
	ask := domain.Ask{Key: proposalKey(in), Kind: domain.AskPropose, Text: in.Why}
	if in.TaskSpec != nil {
		return t.proposeTaskSpec(ctx, s, ask, *in.TaskSpec)
	}
	if in.RepoSpec != nil {
		ask.Spec = &domain.SpecChange{Text: *in.RepoSpec}
	}
	got, err := s.deps.Asks.Propose(ctx, t.task, t.token, ask, files)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	if got.Spec != nil {
		return toolText(fmt.Sprintf("Proposed a repository spec change over v%d. %s", got.Spec.Base, decisionDue(got.ID))), nil, nil
	}
	return toolText(fmt.Sprintf("Proposed %s on branch %s. A person merges or drops it there; carry on with the task.\n", got.Change, got.Branch)), nil, nil
}

// parts are the proposal's home files, its size, and how many of files, repo_spec and task_spec it gives.
func (in proposeArgs) parts() (files []domain.ProposedFile, size, kinds int) {
	size = len(in.Why)
	for _, f := range in.Files {
		files = append(files, domain.ProposedFile{Path: f.Path, Text: f.Text})
		size += len(f.Path) + len(f.Text)
	}
	if len(files) > 0 {
		kinds++
	}
	for _, spec := range []*string{in.RepoSpec, in.TaskSpec} {
		if spec != nil {
			size, kinds = size+len(*spec), kinds+1
		}
	}
	return files, size, kinds
}

func (t taskScope) proposeTaskSpec(ctx context.Context, s *server, ask domain.Ask, text string) (*mcp.CallToolResult, any, error) {
	ask.Spec = &domain.SpecChange{Text: text}
	got, err := s.deps.Asks.ProposeTaskSpec(ctx, t.task, t.token, ask)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	what := "task spec " + got.Spec.File
	if strings.HasPrefix(got.Spec.File, domain.OwnSpecDir) {
		what = "this task's spec"
	}
	return toolText(fmt.Sprintf("Proposed a change to %s over v%d. %s", what, got.Spec.Base, decisionDue(got.ID))), nil, nil
}

// decisionDue tells the agent how the decision on its spec proposal reaches it.
func decisionDue(id int64) string {
	return fmt.Sprintf("A person applies or drops it on the task page; the decision arrives as a message that starts %q. "+
		"End your turn to wait for it, or carry on with work that does not need it.\n", domain.AnswerPrefix(id))
}

func (t taskScope) readSpec(ctx context.Context, s *server) (*mcp.CallToolResult, any, error) {
	v, err := s.deps.Asks.RepoSpec(ctx, t.task, t.token)
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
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
	out := fmt.Sprintf("repository spec v%d follows. Write it whole with your change in repo_spec, with why, and call propose again.\n---\n%s---\nThe keys of a repository spec, each optional:\n%s", v.N, text, keys.String())
	own, err := s.deps.Asks.TaskSpec(ctx, t.task, t.token)
	if errors.Is(err, domain.ErrRefused) {
		return toolText(out), nil, nil
	}
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	return toolText(out + fmt.Sprintf("this task's spec, %s v%d, follows. Write it whole with your change in task_spec, with why, and call propose again.\n---\n%s---\n", own.File, own.N, own.Text)), nil, nil
}

type askArgs struct {
	Question string   `json:"question" jsonschema:"the question, whole, as the person reads it"`
	Options  []string `json:"options,omitempty" jsonschema:"answers the person picks from; they may still reply in their own words"`
}

// addAsk puts a question to a person and returns at once: the answer is typed into the agent's terminal later, so no
// call is held open across a portal restart or a harness's limit on a silent tool.
func (t taskScope) addAsk(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "ask", Description: "Ask a person when the choice is theirs. It returns at once; the answer arrives " +
		"later as a message in your terminal that starts \"moor answer to ask <n>:\". End your turn to wait for it, or carry on with work that does not need it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in askArgs) (*mcp.CallToolResult, any, error) {
			return t.ask(ctx, s, in)
		})
}

func (t taskScope) ask(ctx context.Context, s *server, in askArgs) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.Question) == "" {
		return toolRefusal("an ask needs its question\n"), nil, nil
	}
	list, err := s.deps.Asks.List(ctx, t.task)
	if err != nil {
		return nil, nil, fmt.Errorf("ask: %w", err)
	}
	got, err := s.deps.Asks.Ask(ctx, t.task, t.token, domain.Ask{
		Key: askKey(in, list), Kind: domain.AskQuestion, Text: in.Question, Options: in.Options, Delivery: domain.AnswerDue,
	})
	if res, err := toolRefusalOf(err, "ask"); res != nil || err != nil {
		return res, nil, err
	}
	if got.Answered {
		return toolText(fmt.Sprintf("Ask %d is answered: %s\n", got.ID, got.Answer)), nil, nil
	}
	return toolText(fmt.Sprintf("Asked as ask %d. A person answers it on the task page; the answer arrives as a message that starts %q. "+
		"End your turn to wait for it, or carry on with work that does not need it.\n", got.ID, domain.AnswerPrefix(got.ID))), nil, nil
}

// askKey is the same for a call the model repeats while its ask is open, and new for the same question asked again
// once the last one closed: the count of closed asks of the question is part of it.
func askKey(in askArgs, list []domain.Ask) string {
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(b)
	base := "ask-" + hex.EncodeToString(sum[:])[:16] + "-"
	closed := 0
	for _, a := range list {
		if strings.HasPrefix(a.Key, base) && !a.Open() {
			closed++
		}
	}
	return base + strconv.Itoa(closed)
}

// toolRefusalOf is the tool's answer to a refusal of the use case, and the error of a failure; both are nil for none.
func toolRefusalOf(err error, tool string) (*mcp.CallToolResult, error) {
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, domain.ErrRefused):
		return toolRefusal(strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ") + "\n"), nil
	case errors.Is(err, domain.ErrBadToken):
		return toolRefusal("this tool takes the task's own token\n"), nil
	}
	return nil, fmt.Errorf("%s: %w", tool, err)
}

// proposalKey is the same for the same proposal, so a call repeated finds its ask again.
func proposalKey(in proposeArgs) string {
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}
