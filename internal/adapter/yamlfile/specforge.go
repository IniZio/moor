package yamlfile

import (
	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// grantItems reads the list under one forge entry: access names, and push rules, each a one-key mapping.
func (w *walker) grantItems(n *yaml.Node) ([]domain.ForgeAction, []domain.PushRule) {
	var actions []domain.ForgeAction
	var rules []domain.PushRule
	for _, item := range w.list(n, "forge") {
		if item.Kind == yaml.MappingNode {
			if r, ok := w.pushRule(item); ok {
				rules = append(rules, r)
			}
			continue
		}
		text, ok := w.text(item, "a GitHub access name")
		if !ok {
			continue
		}
		a, err := domain.ParseForgeAction(text)
		if err != nil {
			w.fail(item, "%v", err)
			continue
		}
		actions = append(actions, a)
	}
	return actions, rules
}

// pushRule reads a forge item that is a mapping: push, with the branches it allows and the paths it may change.
func (w *walker) pushRule(item *yaml.Node) (domain.PushRule, bool) {
	o := w.object(item, "a GitHub access", []string{"push"})
	if o == nil {
		return domain.PushRule{}, false
	}
	body, ok := o.get("push")
	if !ok || len(o.order) != 1 || body.Kind != yaml.MappingNode {
		w.fail(item, "a GitHub access that is not a name is push with its branches, alone: push: {branches: [main], paths: [docs/**]}")
		return domain.PushRule{}, false
	}
	p := w.object(body, "push", []string{"branches", "paths"})
	branches := w.required(p, "branches")
	if branches == nil {
		return domain.PushRule{}, false
	}
	rule := domain.PushRule{Branches: w.texts(branches, "branches", "a branch name")}
	if len(rule.Branches) == 0 {
		w.fail(branches, "push lists no branches: give at least one, such as branches: [main]")
	}
	if paths, ok := p.get("paths"); ok {
		rule.Paths = w.texts(paths, "paths", "a path glob")
		if paths.Kind == yaml.SequenceNode && len(paths.Content) == 0 {
			w.fail(paths, "push lists no paths: leave paths out for any path, or give at least one, such as paths: [docs/**]")
		}
	}
	return rule, true
}

// texts reads a list of text items.
func (w *walker) texts(n *yaml.Node, list, item string) []string {
	var out []string
	for _, c := range w.list(n, list) {
		if text, ok := w.text(c, item); ok {
			out = append(out, text)
		}
	}
	return out
}
