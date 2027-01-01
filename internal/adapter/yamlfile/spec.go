package yamlfile

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ParseTaskSpec reads a task spec file into a domain.TaskSpec. Every problem comes back as ParseErrors
// with the line of the key or value at fault. A repository written as owner/name gets domain.DefaultRepoHost.
func ParseTaskSpec(data []byte) (domain.TaskSpec, error) {
	doc, err := load(data)
	if err != nil {
		return domain.TaskSpec{}, err
	}
	w := &walker{}
	spec := w.taskSpec(doc)
	if len(w.errs) > 0 {
		return domain.TaskSpec{}, w.errs
	}
	if err := spec.Validate(); err != nil {
		return domain.TaskSpec{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return spec, nil
}

// ParseOwnSpec reads a task's own spec, task/<id>, as ParseTaskSpec does, except that its prompts are literal text:
// a ${{ in them is kept as typed and never checked as an expression. It has no size cap of its own: the start's request
// cap bounds the prompt it holds.
func ParseOwnSpec(data []byte) (domain.OwnSpec, error) {
	doc, err := decode(data)
	if err != nil {
		return domain.OwnSpec{}, err
	}
	w := &walker{literal: true}
	spec := domain.OwnSpec(w.taskSpec(doc))
	if len(w.errs) > 0 {
		return domain.OwnSpec{}, w.errs
	}
	if err := spec.Validate(); err != nil {
		return domain.OwnSpec{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return spec, nil
}

var specKeys = []string{"name", "repositories", "on", "concurrency", "boxes", "permissions", "prompt", "review", "harness", "model", "results", "outputs", "check", "notify"}

func (w *walker) taskSpec(doc *yaml.Node) domain.TaskSpec {
	var s domain.TaskSpec
	if doc == nil {
		w.failAt(1, "the file is empty")
		return s
	}
	o := w.object(doc.Content[0], "the file", specKeys)
	if o == nil {
		return s
	}
	if text, ok := w.text(w.required(o, "name"), "name"); ok {
		name, err := domain.ParseSpecName(text)
		if err != nil {
			w.fail(o.vals["name"], "%v", err)
		}
		s.Name = name
	}
	s.Repositories = w.specRepositories(o)
	s.On = w.on(w.required(o, "on"))
	s.Concurrency = w.concurrency(o)
	s.Boxes = w.boxes(o)
	s.Prompt = w.prompt(w.required(o, "prompt"), "prompt")
	if n, ok := o.get("review"); ok {
		s.ReviewPrompt = w.prompt(n, "review")
	}
	s.Harness = w.harness(o)
	s.Model = w.model(o, s.Harness)
	s.Forge, s.Hosts, s.Tasks = w.permissions(o)
	s.Results = w.results(o)
	s.Outputs = w.outputs(o)
	s.Notify = w.notify(o)
	return s
}

// notify reads the optional notify key: the sinks a spec's results are told in, each one the domain knows.
func (w *walker) notify(o *object) []domain.NotifySink {
	n, ok := o.get("notify")
	if !ok {
		return nil
	}
	var names []string
	for _, item := range w.list(n, "notify") {
		if text, ok := w.text(item, "a notify sink"); ok {
			names = append(names, text)
		}
	}
	sinks, err := domain.ParseNotifySinks(names)
	if err != nil {
		w.fail(n, "%v", err)
	}
	return sinks
}

// results reads the optional results key: a map from each result word to its outcome, in the file's order. The
// domain checks the words; an empty map is refused here, since leaving the key out is how a spec takes the defaults.
func (w *walker) results(o *object) domain.ResultWords {
	n, ok := o.get("results")
	if !ok {
		return nil
	}
	r := w.object(n, "results", nil)
	if r == nil {
		return nil
	}
	if len(r.order) == 0 {
		w.fail(n, "results lists no word: leave the key out for the default words, %s", domain.DefaultResultWords.List())
		return nil
	}
	words := make(domain.ResultWords, 0, len(r.order))
	for _, word := range r.order {
		if outcome, ok := w.text(r.vals[word], "the outcome of "+strconv.Quote(word)); ok {
			words = append(words, domain.ResultWord{Word: word, Outcome: domain.Outcome(outcome)})
		}
	}
	return words
}

// permissions reads the optional permissions key: its forge entries, a map from "." or a repository to its actions,
// its hosts, listed as a repo spec lists them, and the saved tasks its runs may start. None, or an empty block, grants
// nothing.
func (w *walker) permissions(o *object) ([]domain.ForgeGrant, []domain.HostAllow, []domain.SpecName) {
	n, ok := o.get("permissions")
	if !ok || isNull(n) {
		return nil, nil, nil
	}
	p := w.object(n, "permissions", []string{"forge", "hosts", "push_default", "tasks"})
	if p == nil {
		return nil, nil, nil
	}
	tasks := w.startableTasks(p)
	var hosts []domain.HostAllow
	if h, ok := p.get("hosts"); ok {
		hosts = w.repoHosts(h, domain.TaskHostRefusal)
	}
	grants, ok := w.forgeKey(p)
	if !ok {
		return nil, hosts, tasks
	}
	if d, ok := p.get("push_default"); ok && !isNull(d) {
		w.pushDefault(d, grants)
	}
	return grants, hosts, tasks
}

// forgeKey reads permissions.forge of p, which a task spec and a Box's lines write alike. ok is false for a list.
func (w *walker) forgeKey(p *object) ([]domain.ForgeGrant, bool) {
	f, ok := p.get("forge")
	switch {
	case !ok || isNull(f):
		return nil, true
	case f.Kind == yaml.SequenceNode:
		w.fail(f, "permissions.forge is a map from a repository, or \".\" for the one the run starts on, to its actions: forge: {\".\": [%s]}", strings.Join(w.forgeTexts(f), ", "))
		return nil, false
	}
	return w.forge(f), true
}

// keyNames is true when key, a permissions map key, names the repository of g: "." for the started one.
func keyNames(key string, g domain.ForgeGrant) bool {
	if key == "." || g.Here {
		return key == "." && g.Here
	}
	r, err := domain.ParseRepo(key)
	return err == nil && strings.EqualFold(r.String(), g.Repo.String())
}

// pushDefault reads permissions.push_default, a map from "." or a repository to the path globs a push may change on
// its default branch, into the forge entry of that repository, which must give push.
func (w *walker) pushDefault(d *yaml.Node, grants []domain.ForgeGrant) {
	if d.Kind != yaml.MappingNode {
		w.fail(d, "permissions.push_default is a map from a repository, or \".\", to the paths a push may change on its default branch")
		return
	}
	for i := 0; i+1 < len(d.Content); i += 2 {
		key, val := d.Content[i], d.Content[i+1]
		j := slices.IndexFunc(grants, func(g domain.ForgeGrant) bool { return keyNames(key.Value, g) })
		if j < 0 {
			w.fail(key, "permissions.push_default %s has no permissions.forge entry: grant it push there", key.Value)
			continue
		}
		for _, item := range w.list(val, "push_default") {
			if text, ok := w.text(item, "a path glob"); ok {
				grants[j].DefaultPaths = append(grants[j].DefaultPaths, text)
			}
		}
	}
	if err := domain.ValidateGrants(grants); err != nil {
		w.fail(d, "%v", err)
	}
}

func (w *walker) forgeTexts(f *yaml.Node) []string {
	var out []string
	for _, item := range f.Content {
		out = append(out, item.Value)
	}
	return out
}

func (w *walker) forge(f *yaml.Node) []domain.ForgeGrant {
	if f.Kind != yaml.MappingNode {
		w.fail(f, "permissions.forge must be a mapping")
		return nil
	}
	var out []domain.ForgeGrant
	for i := 0; i+1 < len(f.Content); i += 2 {
		key, val := f.Content[i], f.Content[i+1]
		g := domain.ForgeGrant{Here: key.Value == "."}
		if !g.Here {
			r, err := domain.ParseRepo(key.Value)
			if err != nil {
				w.fail(key, "%v", err)
				continue
			}
			g.Repo = r
		}
		g.Actions, g.Pushes = w.grantItems(val)
		out = append(out, g)
	}
	if err := domain.ValidateGrants(out); err != nil {
		w.fail(f, "%v", err)
	}
	return out
}

// harness reads the optional harness key: a launcher name.
func (w *walker) harness(o *object) string {
	n, ok := o.get("harness")
	if !ok {
		return ""
	}
	text, ok := w.text(n, "harness")
	if !ok {
		return ""
	}
	if _, err := domain.ParseHarness(text); err != nil {
		w.fail(n, "%v", err)
	}
	return text
}

func (w *walker) specRepositories(o *object) []domain.Repo {
	n, ok := o.get("repositories")
	if !ok {
		return nil
	}
	repos := w.repositories(n)
	if len(repos) == 0 && len(w.errs) == 0 {
		w.fail(n, "repositories is empty: leave the key out to mean every allowed repository")
	}
	return repos
}

func (w *walker) concurrency(o *object) domain.Concurrency {
	n, ok := o.get("concurrency")
	if !ok {
		return domain.Concurrency{}
	}
	c := w.object(n, "concurrency", []string{"cancel-in-progress"})
	if c == nil {
		return domain.Concurrency{}
	}
	cancel, ok := c.get("cancel-in-progress")
	return domain.Concurrency{CancelInProgress: ok && w.flag(cancel, "cancel-in-progress")}
}

// boxes reads the optional boxes key: a whole number from 1 to domain.MaxBoxes. Leaving the key out is how a saved task says
// nothing, which the domain reads as 0.
func (w *walker) boxes(o *object) int {
	n, ok := o.get("boxes")
	if !ok {
		return 0
	}
	v, err := strconv.Atoi(n.Value)
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || err != nil || v < 1 || v > domain.MaxBoxes {
		w.fail(n, "boxes must be a whole number from 1 to %d: leave the key out to hold one Box", domain.MaxBoxes)
		return 0
	}
	return v
}

func (w *walker) on(n *yaml.Node) domain.On {
	var on domain.On
	o := w.object(n, "on", []string{"pull_request", "schedule", "workflow_dispatch"})
	if o == nil {
		return on
	}
	if len(o.vals) == 0 {
		w.fail(n, "on needs at least one event")
	}
	if v, ok := o.get("pull_request"); ok {
		on.PullRequest = w.pullRequest(v)
	}
	if v, ok := o.get("schedule"); ok {
		on.Schedule = w.schedule(v)
	}
	if v, ok := o.get("workflow_dispatch"); ok {
		on.WorkflowDispatch = w.dispatch(v)
	}
	return on
}

func (w *walker) pullRequest(n *yaml.Node) *domain.PullRequestOn {
	pr := &domain.PullRequestOn{}
	if isNull(n) {
		return pr
	}
	o := w.object(n, "pull_request", []string{"types", "repositories"})
	if o == nil {
		return pr
	}
	if repos, ok := o.get("repositories"); ok {
		pr.Repositories = w.repositories(repos)
		if len(pr.Repositories) == 0 && len(w.errs) == 0 {
			w.fail(repos, "repositories is empty: leave the key out for every repository the saved task applies to")
		}
	}
	if typesNode, ok := o.get("types"); ok {
		pr.Types = w.pullRequestTypes(typesNode)
	}
	return pr
}

func (w *walker) pullRequestTypes(typesNode *yaml.Node) []domain.PullRequestType {
	var types []domain.PullRequestType
	seen := map[domain.PullRequestType]bool{}
	items := w.list(typesNode, "types")
	if len(items) == 0 && len(w.errs) == 0 {
		w.fail(typesNode, "types is empty: leave the key out for the default types")
	}
	for _, item := range items {
		text, ok := w.text(item, "a pull_request type")
		if !ok {
			continue
		}
		typ, err := domain.ParsePullRequestType(text)
		switch {
		case err != nil:
			w.fail(item, "%v", err)
		case seen[typ]:
			w.fail(item, "pull_request type %s is listed twice", typ)
		default:
			seen[typ] = true
			types = append(types, typ)
		}
	}
	return types
}

func (w *walker) schedule(n *yaml.Node) []domain.ScheduleOn {
	items := w.list(n, "schedule")
	if len(items) == 0 && len(w.errs) == 0 {
		w.fail(n, "schedule needs at least one cron")
	}
	var out []domain.ScheduleOn
	for _, item := range items {
		o := w.object(item, "a schedule entry", []string{"cron", "timezone"})
		text, ok := w.text(w.required(o, "cron"), "cron")
		if !ok {
			continue
		}
		if err := checkCron(text); err != nil {
			w.fail(o.vals["cron"], "%v", err)
			continue
		}
		out = append(out, domain.ScheduleOn{Cron: text, Timezone: w.timezone(o)})
	}
	return out
}

// timezone reads a schedule entry's optional time zone, an IANA name such as Europe/London.
func (w *walker) timezone(o *object) string {
	n, ok := o.get("timezone")
	if !ok {
		return ""
	}
	text, ok := w.text(n, "timezone")
	if !ok {
		return ""
	}
	if err := checkZone(text); err != nil {
		w.fail(n, "%v", err)
		return ""
	}
	return text
}

func (w *walker) dispatch(n *yaml.Node) *domain.DispatchOn {
	d := &domain.DispatchOn{}
	if isNull(n) {
		return d
	}
	o := w.object(n, "workflow_dispatch", []string{"inputs"})
	if o == nil {
		return d
	}
	if in, ok := o.get("inputs"); ok {
		d.Inputs = w.inputs(in)
	}
	return d
}

func (w *walker) inputs(n *yaml.Node) []domain.Input {
	o := w.object(n, "inputs", nil)
	if o == nil {
		return nil
	}
	var out []domain.Input
	for _, name := range o.order {
		if err := domain.CheckInputName(name); err != nil {
			w.fail(o.vals[name], "%v", err)
		}
		out = append(out, w.input(name, o.vals[name]))
	}
	return out
}

func (w *walker) input(name string, n *yaml.Node) domain.Input {
	in := domain.Input{Name: name}
	if isNull(n) {
		return in
	}
	o := w.object(n, "input "+name, []string{"description", "default", "required", "type", "options"})
	if o == nil {
		return in
	}
	if v, ok := o.get("description"); ok {
		in.Description, _ = w.text(v, "description")
	}
	if v, ok := o.get("default"); ok {
		in.Default = w.scalarText(v, "default")
	}
	if v, ok := o.get("required"); ok {
		in.Required = w.flag(v, "required")
	}
	if v, ok := o.get("type"); ok {
		typ, _ := w.text(v, "type")
		in.Type = domain.InputType(typ)
	}
	if v, ok := o.get("options"); ok {
		in.Options = w.texts(v, "options", "an option")
	}
	if err := in.Check(); err != nil {
		w.fail(n, "%v", err)
	}
	return in
}

func (w *walker) scalarText(n *yaml.Node, what string) *string {
	if n.Kind != yaml.ScalarNode || isNull(n) {
		w.fail(n, "%s must be a single value", what)
		return nil
	}
	return &n.Value
}

// prompt reads a prompt or review text and checks its expressions, none in a literal spec's. A template line maps to the file line of a
// literal block exactly, and to the line of the key's value for any other style.
func (w *walker) prompt(n *yaml.Node, what string) string {
	text, ok := w.text(n, what)
	if !ok {
		return ""
	}
	if what == "prompt" && strings.TrimSpace(text) == "" {
		w.fail(n, "prompt is empty")
	}
	if w.literal {
		return text
	}
	var te *domain.TemplateError
	if err := domain.CheckTemplate(text); errors.As(err, &te) {
		line := n.Line + te.Line - 1
		if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			line++
		}
		msg := te.Msg
		if te.Expr != "" {
			msg = "${{ " + te.Expr + " }}: " + msg
		}
		w.failAt(line, "%s: %s", what, msg)
	}
	return text
}
