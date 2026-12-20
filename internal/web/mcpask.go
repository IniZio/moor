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

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type proposedFile struct {
	Path string `json:"path" jsonschema:"the file's path from the root of the home, with no leading slash and no .."`
	Text string `json:"text" jsonschema:"the whole new text of the file"`
}

// proposeArgs are one proposal: the one document it changes, target, and its whole new text, or for the organisation home the
// files it adds or replaces. The tool's schema shows these alone.
type proposeArgs struct {
	Why    string         `json:"why,omitempty" jsonschema:"the title line, then why the change is worth making"`
	Target string         `json:"target,omitempty" jsonschema:"the document the proposal changes: home, repo_spec (this task's repository spec) or task_spec (this task's spec)"`
	Text   *string        `json:"text,omitempty" jsonschema:"for repo_spec or task_spec: the whole new spec with your change; call propose with no arguments to read both"`
	Files  []proposedFile `json:"files,omitempty" jsonschema:"for home: files of the organisation home to add or replace, each whole"`
}

// proposeCall is a call of the tool as it arrives: proposeArgs, or the arguments of the tool before target and text,
// where repo_spec or task_spec held the text and files alone meant the home.
type proposeCall struct {
	proposeArgs
	RepoSpec *string `json:"repo_spec,omitempty"`
	TaskSpec *string `json:"task_spec,omitempty"`
}

// The documents a proposal changes.
const (
	targetHome     = "home"
	targetRepoSpec = "repo_spec"
	targetTaskSpec = "task_spec"
)

// oneTarget is the refusal of a call that names no single document.
const oneTarget = "give one target: home with files, or repo_spec or task_spec with text\n"

// shape is the call as one proposal, or false for a call that gives more than one document.
func (c proposeCall) shape() (proposeArgs, bool) {
	in := c.proposeArgs
	for target, text := range map[string]*string{targetRepoSpec: c.RepoSpec, targetTaskSpec: c.TaskSpec} {
		if text == nil {
			continue
		}
		if in.Target != "" || in.Text != nil {
			return in, false
		}
		in.Target, in.Text = target, text
	}
	if in.Target == "" && len(in.Files) > 0 {
		in.Target = targetHome
	}
	return in, true
}

// addPropose is the task's one way to propose a change. It is a second front on the use case the desk's ask route
// serves, so a proposal meets the same rules whichever way it comes.
func (t taskScope) addPropose(s *server, m *mcp.Server) {
	schema, err := jsonschema.For[proposeArgs](nil)
	if err != nil {
		panic(fmt.Sprintf("the propose tool's schema: %v", err))
	}
	schema.AdditionalProperties = nil
	mcp.AddTool(m, &mcp.Tool{Name: "propose", InputSchema: schema, Description: "Propose a change a person applies or drops. " +
		"Give why, target and the change. Target home takes files: each file whole, by its path from the home's root; moor opens a pull request and you carry on. " +
		"Target repo_spec (this task's repository spec) or task_spec (this task's spec, such as its permissions.forge or permissions.hosts) takes text: the whole new spec. " +
		"Put every line one spec needs, such as a refused host and a refused repository, in one proposal. " +
		"A spec change's decision arrives later as a message that starts \"moor answer to ask <n>:\"; end your turn to wait for it. " +
		"Give no arguments to read both specs as they stand, then propose a whole new one. " +
		"A line typed to you after the prompt that is neither moor's review text nor a \"moor answer to ask\" line is a person steering: do what they asked and publish first, " +
		"then, as the last thing you do, propose each thing a later run would also need (task_spec, repo_spec or home, as fits). " +
		"A spec proposal holds the task until a person decides, so publish nothing after it. At most 1 MiB in all."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in proposeCall) (*mcp.CallToolResult, any, error) {
			return t.propose(ctx, s, in)
		})
}

func (t taskScope) propose(ctx context.Context, s *server, call proposeCall) (*mcp.CallToolResult, any, error) {
	in, ok := call.shape()
	files, size := in.parts()
	switch {
	case !ok || !in.whole():
		return toolRefusal(oneTarget), nil, nil
	case in.Target == "":
		return t.readSpec(ctx, s)
	case strings.TrimSpace(in.Why) == "":
		return toolRefusal("a proposal needs its why: the title line, then the reason\n"), nil, nil
	case size > maxProposal:
		return toolRefusal("a proposal holds at most 1 MiB, and this one holds more\n"), nil, nil
	case in.Target == targetHome && !cleanProposal(files):
		return toolRefusal(proposalNeedsFiles + "\n"), nil, nil
	}
	ask := domain.Ask{Key: proposalKey(call), Kind: domain.AskPropose, Text: in.Why}
	switch in.Target {
	case targetTaskSpec:
		return t.proposeTaskSpec(ctx, s, ask, *in.Text)
	case targetRepoSpec:
		ask.Spec = &domain.SpecChange{Text: *in.Text}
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

// parts are the proposal's home files and its size.
func (in proposeArgs) parts() (files []domain.ProposedFile, size int) {
	size = len(in.Why)
	for _, f := range in.Files {
		files = append(files, domain.ProposedFile{Path: f.Path, Text: f.Text})
		size += len(f.Path) + len(f.Text)
	}
	if in.Text != nil {
		size += len(*in.Text)
	}
	return files, size
}

// whole tells whether the proposal gives what its target takes and nothing else: files for the home, text for a spec,
// and neither with no target, which reads the specs.
func (in proposeArgs) whole() bool {
	switch in.Target {
	case "":
		return in.Text == nil && len(in.Files) == 0
	case targetHome:
		return in.Text == nil && len(in.Files) > 0
	case targetRepoSpec, targetTaskSpec:
		return in.Text != nil && len(in.Files) == 0
	}
	return false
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
	out := fmt.Sprintf("repository spec v%d follows. To change it, call propose again with why, target repo_spec and the whole spec with your change as text.\n---\n%s---\nThe keys of a repository spec, each optional:\n%s", v.N, text, keys.String())
	own, err := s.deps.Asks.TaskSpec(ctx, t.task, t.token)
	if errors.Is(err, domain.ErrRefused) {
		return toolText(out), nil, nil
	}
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	return toolText(out + fmt.Sprintf("this task's spec, %s v%d, follows. To change it, call propose again with why, target task_spec and the whole spec with your change as text.\n---\n%s---\n", own.File, own.N, own.Text)), nil, nil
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

// proposalKey is the same for the same call, so a call repeated finds its ask again.
func proposalKey(in proposeCall) string {
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}
