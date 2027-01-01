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

// proposedEdit is one keyed change of a spec, as the model sends it: domain.SpecEdit.
type proposedEdit struct {
	Key    string `json:"key" jsonschema:"a dotted path of mapping keys, such as prompt, permissions.hosts or on.schedule"`
	Value  string `json:"value,omitempty" jsonschema:"YAML text of the key's whole new value, a scalar, block scalar, list or mapping; it replaces what the key holds or adds the key"`
	Remove bool   `json:"remove,omitempty" jsonschema:"true to drop the key, in place of value"`
}

// proposeArgs are one proposal: the one document it changes, target, and its whole new text or its keyed edits, or for the
// organisation home the files it adds or replaces. The tool's schema shows these alone.
type proposeArgs struct {
	Why        string         `json:"why,omitempty" jsonschema:"the title line, then why the change is worth making"`
	Target     string         `json:"target,omitempty" jsonschema:"the document the proposal changes: home, repo_spec (this repository's settings), task_spec (the saved task this task started from, or this task's stored prompt when no saved task started it) , settings (the organisation settings) or box (the lines of the Box this task works in)"`
	Text       *string        `json:"text,omitempty" jsonschema:"for repo_spec, task_spec, settings or box, only to rewrite the whole document: its whole new text; change keys with edits"`
	Edits      []proposedEdit `json:"edits,omitempty" jsonschema:"for repo_spec, task_spec, settings or box: the keys to change, each set to its whole new value or removed; every other line stays as it is"`
	Files      []proposedFile `json:"files,omitempty" jsonschema:"for home: files of the organisation home to add or replace, each whole"`
	Repository string         `json:"repository,omitempty" jsonschema:"only in a Slack thread with no repository of its own: a repository, as owner/name. With why alone it links a repository moor knows to this thread's channel, and moor writes the slack line. With why and edits of its keys it changes the settings of a repository the thread holds through a link. Alone it reads those settings"`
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
	targetBox      = "box"
)

// oneTarget is the refusal of a call that names no single document.
const oneTarget = "give one target: home with files, or repo_spec, task_spec or settings with edits or text\n"

// noChange is the refusal of a call that names a document but no change to it, by what that document takes.
var noChange = map[string]string{
	targetHome:     "give files: each file whole, by its path from the home's root\n",
	targetRepoSpec: "give edits or text: edits change some keys, text is the whole document\n",
	targetTaskSpec: "give edits or text: edits change some keys, text is the whole document\n",
}

// editsOrText is the refusal of a spec proposal that gives both of its two ways to say the change.
const editsOrText = "give edits or text, not both: edits change some keys, text is the whole document\n"

// editsExample is the edits of one key, as the model sends them.
const editsExample = `[{"key": "permissions.hosts", "value": "[api.example.com]"}]`

// editsHint is how the read of a spec says to change it: by edits of its keys, key the example's.
func editsHint(key string) string {
	return `edits, each a key and its whole new value as YAML, such as edits: [{"key": "` + key + `", "value": "[api.example.com]"}]. Give text only to rewrite the whole document`
}

// shape is the call as one proposal, or false for a call that gives more than one document.
func (c proposeCall) shape() (proposeArgs, bool) {
	in := c.proposeArgs
	for target, text := range map[string]*string{targetRepoSpec: c.RepoSpec, targetTaskSpec: c.TaskSpec} {
		if text == nil {
			continue
		}
		if in.Target != "" || in.Text != nil || len(in.Edits) > 0 {
			return in, false
		}
		in.Target, in.Text = target, text
	}
	if in.Target == "" && len(in.Files) > 0 {
		in.Target = targetHome
	}
	return in, true
}

// addPropose is the task's one way to propose a change.
func (t taskScope) addPropose(s *server, m *mcp.Server) {
	schema, err := jsonschema.For[proposeArgs](nil)
	if err != nil {
		panic(fmt.Sprintf("the propose tool's schema: %v", err))
	}
	schema.AdditionalProperties = nil
	mcp.AddTool(m, &mcp.Tool{Name: "propose", InputSchema: schema, Description: "Propose a change a person applies or drops. " +
		"Give why, target and the change. Target home takes files: each file whole, by its path from the home's root; moor opens a pull request and you carry on. " +
		"Target repo_spec (this repository's settings), task_spec (the saved task this task started from, or this task's stored prompt when no saved task started it) or settings (the organisation settings): change keys with edits, each a dotted key and its whole new value as YAML, or remove, such as " + editsExample + "; give text, never with edits, only to rewrite the whole document. " +
		"To read another repository, add it to read in repo_spec, which every task on this repository then reads; propose permissions.forge in task_spec only to push or write there. " +
		"A rule of the settings whose name holds a dot is changed with text. " +
		"Target box changes permissions.hosts of the Box this task works in: lines that give no more access take effect at once, and others wait for the Box's maker; target box with no change reads them. " +
		"In a Slack thread with no repository of its own, give repository with why alone to propose linking a repository moor knows to this thread's channel; once linked, give repository with why and edits of its keys to change its settings, or repository alone to read them. " +
		"Put every line one document needs, such as a refused host and a refused repository, in one proposal. " +
		"A change's decision arrives later as a message that starts \"moor answer to ask <n>:\"; end your turn to wait for it. " +
		"Give no arguments to read this repository's settings and the task_spec document as they stand, and target settings with no change to read the organisation settings. " +
		"At most 1 MiB in all."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in proposeCall) (*mcp.CallToolResult, any, error) {
			return t.propose(ctx, s, in)
		})
}

func (t taskScope) propose(ctx context.Context, s *server, call proposeCall) (*mcp.CallToolResult, any, error) {
	if call.Repository != "" {
		return t.proposeLink(ctx, s, call)
	}
	in, ok := call.shape()
	files, size := in.parts()
	switch {
	case ok && in.isDoc() && in.Text != nil && len(in.Edits) > 0 && len(in.Files) == 0:
		return toolRefusal(editsOrText), nil, nil
	case ok && in.Text == nil && len(in.Edits) == 0 && len(in.Files) == 0 && noChange[in.Target] != "":
		return toolRefusal(noChange[in.Target]), nil, nil
	case !ok || !in.whole():
		return toolRefusal(oneTarget), nil, nil
	case in.Target == "":
		return t.readSpec(ctx, s)
	case in.Target == targetSettings && in.Text == nil && len(in.Edits) == 0:
		res, err := readSettings(ctx, s, "why")
		return res, nil, err
	case in.Target == targetBox && in.Text == nil && len(in.Edits) == 0:
		return t.proposeBox(ctx, s, domain.Ask{})
	case strings.TrimSpace(in.Why) == "":
		return toolRefusal("a proposal needs its why: the title line, then the reason\n"), nil, nil
	case size > maxProposal:
		return toolRefusal(tooBig), nil, nil
	case in.Target == targetHome && !cleanProposal(files):
		return toolRefusal(proposalNeedsFiles + "\n"), nil, nil
	}
	ask := domain.Ask{Key: proposalKey(call), Kind: domain.AskPropose, Text: in.Why}
	switch in.Target {
	case targetTaskSpec:
		ask.Spec, ask.SpecEdits = in.specChange()
		return t.proposeDoc(ctx, s, in, ask, func(ask domain.Ask) (domain.Ask, error) {
			return s.deps.Asks.ProposeTaskSpec(ctx, t.task, t.token, ask, func() (bool, error) { return t.nobodyDecides(ctx, s, ask) })
		})
	case targetSettings:
		ask.Spec, ask.SpecEdits = in.specChange()
		ask.Spec.File = domain.SettingsDoc
		return t.proposeDoc(ctx, s, in, ask, func(ask domain.Ask) (domain.Ask, error) {
			return s.deps.Asks.ProposeSettings(ctx, t.task, t.token, ask)
		})
	case targetBox:
		ask.Spec, ask.SpecEdits = in.specChange()
		return t.proposeBox(ctx, s, ask)
	case targetRepoSpec:
		ask.Spec, ask.SpecEdits = in.specChange()
	}
	return t.proposeDoc(ctx, s, in, ask, func(ask domain.Ask) (domain.Ask, error) {
		return s.deps.Asks.Propose(ctx, t.task, t.token, ask, files)
	})
}

// proposeLink answers a call that names a repository: with why alone it proposes the link of the repository to this
// thread's channel, with why and edits the change of the settings of a repository the thread holds through its link,
// and with neither it reads those settings.
func (t taskScope) proposeLink(ctx context.Context, s *server, call proposeCall) (*mcp.CallToolResult, any, error) {
	in := call.proposeArgs
	if call.RepoSpec != nil || call.TaskSpec != nil || in.Text != nil || len(in.Files) > 0 || (in.Target != "" && in.Target != targetRepoSpec) {
		return toolRefusal(domain.LinkAlone + "\n"), nil, nil
	}
	if task, err := s.deps.Tasks.Load(ctx, t.task); err != nil || !task.OwnsNoRepo {
		return toolRefusal(domain.LinkOwnRepo + "\n"), nil, err
	}
	switch {
	case len(in.Edits) > 0:
		return t.proposeHeld(ctx, s, call)
	case strings.TrimSpace(in.Why) == "":
		return t.readHeld(ctx, s, call.Repository)
	}
	in.Target = targetRepoSpec
	ask := domain.Ask{Key: proposalKey(call), Kind: domain.AskPropose, Text: in.Why, Spec: &domain.SpecChange{}}
	return t.proposeDoc(ctx, s, in, ask, func(ask domain.Ask) (domain.Ask, error) {
		return s.deps.Asks.ProposeLink(ctx, t.task, t.token, ask, call.Repository)
	})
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
	for _, e := range in.Edits {
		size += len(e.Key) + len(e.Value)
	}
	return files, size
}

// isDoc tells whether the proposal's target is a document kept as text: one of the two specs, or the settings.
func (in proposeArgs) isDoc() bool {
	return in.Target == targetRepoSpec || in.Target == targetTaskSpec || in.Target == targetSettings || in.Target == targetBox
}

// specChange is the change to a spec the proposal gives: its text, or its edits for the portal to apply to the
// spec's newest text.
func (in proposeArgs) specChange() (*domain.SpecChange, []domain.SpecEdit) {
	if in.Text != nil {
		return &domain.SpecChange{Text: *in.Text}, nil
	}
	edits := make([]domain.SpecEdit, len(in.Edits))
	for i, e := range in.Edits {
		edits[i] = domain.SpecEdit{Key: e.Key, Value: e.Value, Remove: e.Remove}
	}
	return &domain.SpecChange{}, edits
}

// whole tells whether the proposal gives what its target takes and nothing else: files for the home, text or edits for a
// spec, no files for the settings, which with no change are read, and nothing with no target, which reads the specs.
func (in proposeArgs) whole() bool {
	switch in.Target {
	case "":
		return in.Text == nil && len(in.Edits) == 0 && len(in.Files) == 0
	case targetHome:
		return in.Text == nil && len(in.Edits) == 0 && len(in.Files) > 0
	case targetRepoSpec, targetTaskSpec:
		return (in.Text != nil) != (len(in.Edits) > 0) && len(in.Files) == 0
	case targetSettings, targetBox:
		return len(in.Files) == 0
	}
	return false
}

func (t taskScope) proposeDoc(ctx context.Context, s *server, in proposeArgs, ask domain.Ask, propose func(domain.Ask) (domain.Ask, error)) (*mcp.CallToolResult, any, error) {
	if in.isDoc() && in.Target != targetTaskSpec {
		if nobody, err := t.nobodyDecides(ctx, s, ask); err != nil || nobody {
			return toolRefusal(nobodyLine("why", ask.Text)), nil, err
		}
	}
	got, err := propose(ask)
	if errors.Is(err, domain.ErrNobodyDecides) {
		return toolRefusal(nobodyLine("why", ask.Text)), nil, nil
	}
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	switch {
	case got.KeptByTry():
		return toolText(got.Answer), nil, nil
	case got.SavedByAgent():
		return toolText(fmt.Sprintf("Took effect: v%d of %s is saved. It gives no more access, so no person applies it.\n", got.Spec.Base+1, got.DocNoun())), nil, nil
	case got.Spec == nil:
		return toolText(fmt.Sprintf("Proposed %s on branch %s. A person merges or drops it there; carry on with the task.\n", got.Change, got.Branch)), nil, nil
	case !got.Open():
		return toolText(proposedBefore(got)), nil, nil
	}
	return toolText(fmt.Sprintf("Proposed a change to %s over v%d. %s", got.DocNoun(), got.Spec.Base, decisionDue(got))), nil, nil
}

// nobodyDecides tells whether the proposal ask of this task reaches nobody who decides it. A task a Try measures has
// nobody to decide, and keeps its proposals apart, so it is never refused for that.
func (t taskScope) nobodyDecides(ctx context.Context, s *server, ask domain.Ask) (bool, error) {
	task, err := s.deps.Tasks.Load(ctx, t.task)
	if err != nil {
		return false, fmt.Errorf("propose: %w", err)
	}
	if task.Measured() {
		return false, nil
	}
	ask.Task = t.task
	return s.nobodyDecides(ctx, &task, ask)
}

// proposedBefore is the answer to a call whose proposal an earlier call made and a person decided: its number and how it ended.
func proposedBefore(got domain.Ask) string {
	return fmt.Sprintf("This change was proposed before as ask %d, which ended as %s.\n", got.ID, got.Answer)
}

// decisionDue tells the agent how the decision on its spec proposal reaches it.
func decisionDue(a domain.Ask) string {
	where := "on the task page"
	if a.Spec != nil && a.Spec.Kind().OnCard() {
		where += " or, when the task has a Slack thread, on its card there"
	}
	return fmt.Sprintf("A person applies or drops it %s; the decision arrives as a message that starts %q. "+
		"End your turn to wait for it, or carry on with work that does not need it.\n", where, domain.AnswerPrefix(a.ID))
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
	out := fmt.Sprintf("v%d of %s follows. To change it, call propose again with why, target repo_spec and %s.\n```yaml\n%s```\nThe keys of the repository settings, each optional:\n%s", v.N, domain.DocNounOf(""), editsHint("hosts"), text, keys.String())
	own, err := s.deps.Asks.TaskSpec(ctx, t.task, t.token)
	if errors.Is(err, domain.ErrRefused) {
		return toolText(out), nil, nil
	}
	if res, err := toolRefusalOf(err, "propose"); res != nil || err != nil {
		return res, nil, err
	}
	return toolText(out + fmt.Sprintf("v%d of %s follows. To change it, call propose again with why, target task_spec and %s.\n```yaml\n%s```\n", own.N, domain.DocNounOf(own.File), editsHint("permissions.hosts"), own.Text)), nil, nil
}

type askArgs struct {
	Question string   `json:"question" jsonschema:"the question, whole, as the person reads it"`
	Options  []string `json:"options,omitempty" jsonschema:"answers the person picks from; they may still reply in their own words"`
}

// addAsk puts a question to a person and returns at once: the answer is typed into the agent's terminal later, so no
// call is held open across a portal restart or a harness's limit on a silent tool.
func (t taskScope) addAsk(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "ask", Description: "Ask a person when the choice is theirs. It returns at once; the answer arrives " +
		"later as a message in your terminal that starts \"moor answer to ask <n>:\". End your turn to wait for it, or carry on with work that does not need it. " +
		strconv.Itoa(parkMinutes) + " minutes after your turn ends with no answer, this task gives up its host slot and its Boxes fall asleep with everything in them kept; they wake when it has its slot again."},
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
func proposalKey(in any) string {
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}
