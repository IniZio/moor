package yamlfile

import (
	"fmt"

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
