package yamlfile

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ApplyEdits applies edits in order to the document text and keeps every key, comment and the order of the keys it did
// not edit as typed. An edit sets a key to a whole new value or drops it. A key whose parents the document lacks makes
// them. An edit whose path runs through what is not a mapping, whose value is not YAML, or that gives not exactly one
// of a value and remove, is refused naming its key, and nothing is applied.
func ApplyEdits(text []byte, edits []domain.SpecEdit) ([]byte, error) {
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping()}}
	}
	root := doc.Content[0]
	if isNull(root) {
		root = mapping()
		doc.Content[0] = root
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: the document is not a mapping, so it holds no key to edit", ErrInvalid)
	}
	for _, e := range edits {
		if err := applyEdit(root, e); err != nil {
			return nil, err
		}
	}
	return encode(doc)
}

func applyEdit(root *yaml.Node, e domain.SpecEdit) error {
	path := strings.Split(e.Key, ".")
	if slices.Contains(path, "") {
		return fmt.Errorf("%w: edit %q: a key is a dotted path of keys, such as permissions.hosts", ErrInvalid, e.Key)
	}
	val, err := newValue(e)
	if err != nil {
		return err
	}
	parent, err := parentOf(root, path, e)
	if err != nil || parent == nil {
		return err
	}
	if last := path[len(path)-1]; e.Remove {
		dropKey(parent, last)
	} else {
		setKey(parent, last, val)
	}
	return nil
}

// newValue is the node an edit sets its key to, or nil for an edit that removes it.
func newValue(e domain.SpecEdit) (*yaml.Node, error) {
	switch {
	case e.Remove && e.Value != "":
		return nil, fmt.Errorf("%w: edit %q gives a value and remove: give one", ErrInvalid, e.Key)
	case e.Remove:
		return nil, nil
	}
	return valueOfEdit(e)
}

// parentOf is the mapping that holds the last key of path, made when the document lacks it. It is nil for a removal
// of a key whose parents are not there.
func parentOf(root *yaml.Node, path []string, e domain.SpecEdit) (*yaml.Node, error) {
	m := root
	for i, seg := range path[:len(path)-1] {
		next := value(m, seg)
		switch {
		case e.Remove && (next == nil || isNull(next)):
			return nil, nil
		case next == nil || isNull(next):
			next = mapping()
			setKey(m, seg, next)
		case next.Kind != yaml.MappingNode:
			return nil, fmt.Errorf("%w: edit %q: %q is not a mapping, so it holds no key %q", ErrInvalid, e.Key, strings.Join(path[:i+1], "."), path[i+1])
		}
		m = next
	}
	return m, nil
}

// valueOfEdit reads the YAML text of an edit's value as one node.
func valueOfEdit(e domain.SpecEdit) (*yaml.Node, error) {
	doc, err := load([]byte(e.Value))
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: edit %q: the value is not valid YAML: %w", ErrInvalid, e.Key, err)
	case doc == nil:
		return nil, fmt.Errorf("%w: edit %q gives neither a value nor remove: give one", ErrInvalid, e.Key)
	}
	return doc.Content[0], nil
}

// setKey puts val under key in m, in place of what the key holds, which hands its comments on, or at the end.
func setKey(m *yaml.Node, key string, val *yaml.Node) {
	i := keyIndex(m, key)
	if i < 0 {
		m.Content = append(m.Content, str(key), val)
		return
	}
	was := m.Content[i+1]
	val.HeadComment, val.LineComment, val.FootComment = joinComments(was.HeadComment, val.HeadComment), joinComments(was.LineComment, val.LineComment), joinComments(was.FootComment, val.FootComment)
	m.Content[i+1] = val
}
