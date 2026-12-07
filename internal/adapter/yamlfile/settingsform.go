package yamlfile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ApplyGeneralForm writes the General tab's default agent onto the settings document and keeps every other key and
// comment as typed. The default agent onto a document that names none changes nothing.
func ApplyGeneralForm(text []byte, agent string) ([]byte, error) {
	return applySettingsForm(text, func(p *formPatch, root *yaml.Node) {
		n := value(root, "harness")
		switch {
		case n == nil && agent == domain.DefaultHarness:
		case n != nil && n.Kind == yaml.ScalarNode:
			if n.Value != agent {
				n.Value, n.Tag, n.Style, p.changed = agent, "!!str", 0, true
			}
		default:
			p.set(root, "harness", str(agent))
		}
	})
}

// ApplyNetworkForm writes the Network tab's branches, preset and hosts onto the settings document and keeps every other
// key, rule and comment as typed.
func ApplyNetworkForm(text []byte, f domain.NetworkForm) ([]byte, error) {
	return applySettingsForm(text, func(p *formPatch, root *yaml.Node) {
		p.branches(root, f.Branches)
		p.preset(root, f.Preset)
		rules := mappingAt(root, "rules")
		for _, name := range f.Remove {
			p.drop(rules, name)
		}
		if f.Add != nil {
			p.set(rules, ruleName(rules, f.Add.Host), hostRuleNode(*f.Add))
		}
		p.attach(root, "rules", rules)
	})
}

// branches sets protected_branches, where no key means the preset and an empty list means none.
func (p *formPatch) branches(root *yaml.Node, bs []domain.BranchPattern) {
	texts := make([]string, len(bs))
	for i, b := range bs {
		texts[i] = string(b)
	}
	n := value(root, "protected_branches")
	switch {
	case n == nil && slices.Equal(bs, domain.PresetBranches()):
	case len(texts) == 0:
		if n == nil || n.Kind != yaml.SequenceNode || len(n.Content) > 0 {
			p.set(root, "protected_branches", seq(true, nil))
		}
	default:
		p.list(root, "protected_branches", texts, func(item *yaml.Node, text string) bool { return item.Value == text })
	}
}

func (p *formPatch) preset(root *yaml.Node, c domain.PresetChoice) {
	n := value(root, "preset_hosts")
	switch {
	case c == domain.PresetAll:
		p.drop(root, "preset_hosts")
	case c == domain.PresetNone && (n == nil || n.Kind != yaml.SequenceNode || len(n.Content) > 0):
		p.set(root, "preset_hosts", seq(true, nil))
	}
}

// ruleName names a new rule after its host, with a number after it when the document has a rule of that name.
func ruleName(rules *yaml.Node, h domain.HostPort) string {
	base := strings.TrimPrefix(string(h.Host), "*.")
	if h.Port != domain.DefaultPort {
		base += "-" + strconv.Itoa(h.Port)
	}
	base = strings.Trim(base[:min(len(base), 56)], ".-")
	name := base
	for i := 2; keyIndex(rules, name) >= 0; i++ {
		name = base + "-" + strconv.Itoa(i)
	}
	return name
}

func hostRuleNode(r domain.HostRule) *yaml.Node {
	m := mapping(str("hosts"), seq(true, []string{r.Host.String()}))
	if r.Credential != "" {
		inject := mapping(str("header"), str(domain.BearerInject.Name), str("form"), str(domain.BearerInject.Form))
		inject.Style = yaml.FlowStyle
		m.Content = append(m.Content, str("credential"), str(r.Credential), str("inject"), inject)
	}
	allow := str(domain.AnyText)
	allow.Style = yaml.DoubleQuotedStyle
	if len(r.Methods) > 0 {
		methods := make([]string, len(r.Methods))
		for i, mt := range r.Methods {
			methods[i] = string(mt)
		}
		allow = seq(true, []string{strings.Join(methods, "|") + " " + domain.AnyPath})
	}
	m.Content = append(m.Content, str("allow"), allow)
	return m
}

// applySettingsForm runs edit on the settings document's root mapping, and gives text back as it is when edit changed
// nothing.
func applySettingsForm(text []byte, edit func(p *formPatch, root *yaml.Node)) ([]byte, error) {
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	if doc == nil || isNull(doc.Content[0]) {
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping()}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: the settings are a mapping", ErrInvalid)
	}
	p := &formPatch{}
	edit(p, root)
	if !p.changed {
		return text, nil
	}
	return encode(doc)
}
