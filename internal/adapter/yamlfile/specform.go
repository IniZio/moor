package yamlfile

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ApplySpecForm writes the saved task form's fields onto the document text and keeps every other key and comment as
// typed. A field the form did not change leaves its part of the document alone, and a form that changed nothing gives
// text back as it is. A document with no name gets name, the saved task's slug.
func ApplySpecForm(text []byte, name string, f domain.SpecForm) ([]byte, error) {
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping()}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: a saved task is a mapping", ErrInvalid)
	}
	p := &formPatch{}
	if value(root, "name") == nil {
		p.set(root, "name", str(name))
	}
	p.prompt(root, f.Prompt)
	p.triggers(p.child(root, "on"), f)
	p.repositories(root, f.Repositories)
	if f.Harness != "" {
		p.scalar(root, "harness", f.Harness)
	}
	p.permissions(root, f)
	if !p.changed {
		return text, nil
	}
	return encode(doc)
}

// formPatch edits a document's nodes and notes whether any edit changed it.
type formPatch struct{ changed bool }

func (p *formPatch) set(m *yaml.Node, key string, val *yaml.Node) {
	p.changed = true
	if i := keyIndex(m, key); i >= 0 {
		m.Content[i+1] = val
		return
	}
	m.Content = append(m.Content, str(key), val)
}

func (p *formPatch) drop(m *yaml.Node, key string) {
	if _, dropped := dropKey(m, key); dropped {
		p.changed = true
	}
}

// child is the mapping under key, made when the document has none there.
func (p *formPatch) child(m *yaml.Node, key string) *yaml.Node {
	if n := value(m, key); n != nil && n.Kind == yaml.MappingNode {
		return n
	}
	n := mapping()
	p.set(m, key, n)
	return n
}

func (p *formPatch) prompt(root *yaml.Node, text string) {
	n := value(root, "prompt")
	if n != nil && n.Kind == yaml.ScalarNode && n.Value == text {
		return
	}
	val := str(text)
	if strings.Contains(text, "\n") {
		val.Style = yaml.LiteralStyle
	}
	p.set(root, "prompt", val)
}

func (p *formPatch) triggers(on *yaml.Node, f domain.SpecForm) {
	p.toggle(on, "workflow_dispatch", f.ByHand)
	p.toggle(on, "pull_request", f.PullRequest)
	if f.Schedule == nil {
		p.drop(on, "schedule")
		return
	}
	list := value(on, "schedule")
	if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) != 1 || list.Content[0].Kind != yaml.MappingNode {
		list = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{mapping()}}
		p.set(on, "schedule", list)
	}
	entry := list.Content[0]
	p.scalar(entry, "cron", f.Schedule.Cron)
	p.scalar(entry, "timezone", f.Schedule.Timezone)
}

// toggle adds key with no value when on and drops it when off. A key already there keeps what it holds.
func (p *formPatch) toggle(m *yaml.Node, key string, on bool) {
	switch has := value(m, key) != nil; {
	case on && !has:
		p.set(m, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"})
	case !on && has:
		p.drop(m, key)
	}
}

// scalar sets key to text, and drops it for no text.
func (p *formPatch) scalar(m *yaml.Node, key, text string) {
	n := value(m, key)
	switch {
	case text == "":
		p.drop(m, key)
	case n == nil || n.Kind != yaml.ScalarNode || n.Value != text:
		p.set(m, key, str(text))
	}
}

func (p *formPatch) repositories(root *yaml.Node, repos []domain.Repo) {
	texts := make([]string, len(repos))
	for i, r := range repos {
		texts[i] = repoText(r)
	}
	p.list(root, "repositories", texts, func(item *yaml.Node, text string) bool {
		a, errA := domain.ParseRepo(item.Value)
		b, errB := domain.ParseRepo(text)
		return errA == nil && errB == nil && a == b
	})
}

// repoText writes a repository as the documents do: owner/name on the default host.
func repoText(r domain.Repo) string {
	if r.Host == domain.DefaultRepoHost {
		return string(r.Path)
	}
	return r.String()
}

func (p *formPatch) permissions(root *yaml.Node, f domain.SpecForm) {
	perms := mappingAt(root, "permissions")
	forge := mappingAt(perms, "forge")
	p.access(forge, f.Access)
	p.attach(perms, "forge", forge)
	hosts := make([]string, len(f.Hosts))
	for i, h := range f.Hosts {
		hosts[i] = h.String()
	}
	p.list(perms, "hosts", hosts, func(item *yaml.Node, text string) bool { return hostOfItem(item).String() == text })
	p.attach(root, "permissions", perms)
}

// mappingAt is the mapping under key, or a new one not yet in m.
func mappingAt(m *yaml.Node, key string) *yaml.Node {
	if n := value(m, key); n != nil && n.Kind == yaml.MappingNode {
		return n
	}
	return mapping()
}

// attach puts the mapping n under key once it holds something, and drops key once n, already there, holds nothing.
func (p *formPatch) attach(m *yaml.Node, key string, n *yaml.Node) {
	there := value(m, key) == n
	switch {
	case len(n.Content) == 0 && there:
		p.drop(m, key)
	case len(n.Content) > 0 && !there:
		p.set(m, key, n)
	}
}

// access sets the "." entry of permissions.forge to actions, in the order the schema lists them.
func (p *formPatch) access(forge *yaml.Node, actions []domain.ForgeAction) {
	var now []string
	if n := value(forge, "."); n != nil {
		for _, item := range n.Content {
			now = append(now, item.Value)
		}
	}
	want := make([]string, len(actions))
	for i, a := range actions {
		want[i] = string(a)
	}
	slices.Sort(now)
	if slices.Equal(now, slices.Sorted(slices.Values(want))) {
		return
	}
	if len(want) == 0 {
		p.drop(forge, ".")
		return
	}
	p.set(forge, ".", seq(true, want))
}

// list sets key to the items texts names, in order: an item the document has keeps its node, which same matches, and
// a new one is written as its text. No items drops the key.
func (p *formPatch) list(m *yaml.Node, key string, texts []string, same func(item *yaml.Node, text string) bool) {
	old := value(m, key)
	if old == nil || old.Kind != yaml.SequenceNode {
		old = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	}
	items := make([]*yaml.Node, len(texts))
	for i, t := range texts {
		items[i] = str(t)
		if j := slices.IndexFunc(old.Content, func(n *yaml.Node) bool { return same(n, t) }); j >= 0 {
			items[i] = old.Content[j]
		}
	}
	switch {
	case slices.Equal(items, old.Content) && value(m, key) != nil:
	case len(items) == 0:
		p.drop(m, key)
	default:
		next := *old
		next.Content = items
		p.set(m, key, &next)
	}
}
