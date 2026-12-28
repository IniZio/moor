package yamlfile

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ApplyEdits applies edits in order to the document text. An edit sets a key to a whole new value or drops it, and
// rewrites only that key's lines: every other byte stays as typed, comments and blank lines included. A key whose
// parents the document lacks makes them. An edit whose path runs through what is not a mapping, whose value is not
// YAML, or that gives not exactly one of a value and remove, is refused naming its key, and nothing is applied.
func ApplyEdits(text []byte, edits []domain.SpecEdit) ([]byte, error) {
	for _, e := range edits {
		next, err := applyEdit(text, e)
		if err != nil {
			return nil, err
		}
		text = next
	}
	return text, nil
}

// EditRepoSpec is ApplyEdits over a stored repository spec, read first as AllowRepoHost reads it: without the secret
// key a stored spec's secrets blocks may hold, which a spec being saved may not say.
func EditRepoSpec(text []byte, edits []domain.SpecEdit) ([]byte, error) {
	_, text, err := ReadRepoSpec(text)
	if err != nil {
		return nil, err
	}
	return ApplyEdits(text, edits)
}

func applyEdit(text []byte, e domain.SpecEdit) ([]byte, error) {
	path := strings.Split(e.Key, ".")
	if slices.Contains(path, "") {
		return nil, fmt.Errorf("%w: edit %q: a key is a dotted path of keys, such as permissions.hosts", ErrInvalid, e.Key)
	}
	val, err := newValue(e)
	if err != nil {
		return nil, err
	}
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	if doc == nil || isNull(doc.Content[0]) {
		return addToEmpty(text, doc, path, e, val)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: the document is not a mapping, so it holds no key to edit", ErrInvalid)
	}
	at := placeOf(text, root, path)
	if err := editTree(root, path, e, val); err != nil {
		return nil, err
	}
	if at == nil {
		return encode(doc)
	}
	return at.rewrite(text, e.Remove && at.depth == len(path)-1)
}

// rewrite puts the lines of the place's key as the edited tree holds them in text, or drops them for a removed key.
func (at *place) rewrite(text []byte, removed bool) ([]byte, error) {
	if removed {
		return slices.Concat(text[:at.start], text[at.end:]), nil
	}
	i := keyIndex(at.m, at.key)
	if i < 0 {
		return text, nil
	}
	lines, err := renderEntry(at.m.Content[i], at.m.Content[i+1], at.indent)
	if err != nil {
		return nil, err
	}
	if at.start > 0 && text[at.start-1] != '\n' {
		lines = append([]byte("\n"), lines...)
	}
	return slices.Concat(text[:at.start], lines, text[at.end:]), nil
}

// addToEmpty is the edit of a document with no keys: the new key's lines after whatever comments it holds.
func addToEmpty(text []byte, doc *yaml.Node, path []string, e domain.SpecEdit, val *yaml.Node) ([]byte, error) {
	root := mapping()
	if err := editTree(root, path, e, val); err != nil || len(root.Content) == 0 {
		return text, err
	}
	if doc != nil && len(bytes.TrimSpace(stripComments(text))) > 0 {
		doc.Content[0] = root
		return encode(doc)
	}
	lines, err := renderEntry(root.Content[0], root.Content[1], 0)
	if err != nil {
		return nil, err
	}
	if len(text) > 0 && text[len(text)-1] != '\n' {
		text = append(text, '\n')
	}
	return append(text, lines...), nil
}

// stripComments is text without its comment lines, to tell a document of comments alone from one such as ~.
func stripComments(text []byte) []byte {
	var out []byte
	for _, l := range bytes.SplitAfter(text, []byte("\n")) {
		if t := bytes.TrimSpace(l); len(t) > 0 && t[0] != '#' {
			out = append(out, l...)
		}
	}
	return out
}

// editTree makes the edit in the tree of root.
func editTree(root *yaml.Node, path []string, e domain.SpecEdit, val *yaml.Node) error {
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

// place is where an edit goes in the text: the bytes from start to end, the lines of key in the block mapping m, at
// depth on the path, are rewritten. A new key has start and end both after the last line of m.
type place struct {
	m          *yaml.Node
	key        string
	depth      int
	start, end int
	indent     int
}

// placeOf is the place of the deepest key on path the text holds in block style, or of a new key added to a block
// mapping it holds; nil when the document gives no such place, such as a mapping written {a: 1}.
func placeOf(text []byte, root *yaml.Node, path []string) *place {
	var at *place
	m := root
	for depth, seg := range path {
		if m.Kind != yaml.MappingNode || m.Style&yaml.FlowStyle != 0 || len(m.Content) == 0 {
			return at
		}
		i := keyIndex(m, seg)
		if i < 0 {
			return newKeyPlace(text, m, seg, depth, at)
		}
		start, end, ok := entryRange(text, m.Content[i], m.Content[i+1])
		if !ok {
			return at
		}
		at = &place{m: m, key: seg, depth: depth, start: start, end: end, indent: m.Content[i].Column - 1}
		m = m.Content[i+1]
	}
	return at
}

// newKeyPlace is the place of a new key seg in the block mapping m: after the last line of its last key. It is at, the
// place of m's own key, when that last key does not start its line.
func newKeyPlace(text []byte, m *yaml.Node, seg string, depth int, at *place) *place {
	_, end, ok := entryRange(text, m.Content[len(m.Content)-2], m.Content[len(m.Content)-1])
	if !ok {
		return at
	}
	return &place{m: m, key: seg, depth: depth, start: end, end: end, indent: m.Content[0].Column - 1}
}

// entryRange is the bytes of a block mapping's key and its value: from the start of the key's line through the last
// line, before the next line as shallow as the key, that is deeper than the key or, for a list written at the key's
// depth, starts with a dash. Blank lines and comments after it are not in it. ok is false for a key that does not
// start its line.
func entryRange(text []byte, key, val *yaml.Node) (start, end int, ok bool) {
	lines := bytes.SplitAfter(text, []byte("\n"))
	if key.Line < 1 || key.Line > len(lines) {
		return 0, 0, false
	}
	for _, l := range lines[:key.Line-1] {
		start += len(l)
	}
	indent := key.Column - 1
	if len(lines[key.Line-1]) < indent || strings.TrimSpace(string(lines[key.Line-1][:indent])) != "" {
		return 0, 0, false
	}
	listAtKey := val.Kind == yaml.SequenceNode && val.Style&yaml.FlowStyle == 0
	end = start + len(lines[key.Line-1])
	return start, end + valueLength(lines[key.Line:], indent, listAtKey), true
}

// valueLength is the bytes of the lines after a key at indent that hold its value, through the last of them that is
// not blank.
func valueLength(lines [][]byte, indent int, listAtKey bool) int {
	n, at := 0, 0
	for _, l := range lines {
		at += len(l)
		body := strings.TrimLeft(string(l), " ")
		if strings.TrimSpace(body) == "" {
			continue
		}
		if !inEntry(len(l)-len(body), indent, listAtKey && strings.HasPrefix(body, "-")) {
			break
		}
		n = at
	}
	return n
}

// inEntry tells whether a line that holds text at depth belongs to the value of a key at indent: deeper than the key,
// or at its depth an item of the key's block list.
func inEntry(depth, indent int, listItem bool) bool {
	return depth > indent || depth == indent && listItem
}

// renderEntry is the lines of key with val, as the encoder writes them, moved right by indent spaces. The comments
// above and below the key stay where the text has them.
func renderEntry(key, val *yaml.Node, indent int) ([]byte, error) {
	k, v := *key, *val
	k.HeadComment, k.FootComment, v.FootComment = "", "", ""
	out, err := encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping(&k, &v)}})
	if err != nil || indent == 0 {
		return out, err
	}
	pad := strings.Repeat(" ", indent)
	var b bytes.Buffer
	for _, l := range bytes.SplitAfter(out, []byte("\n")) {
		if len(bytes.TrimSpace(l)) > 0 {
			b.WriteString(pad)
		}
		b.Write(l)
	}
	return b.Bytes(), nil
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

// valueOfEdit reads the YAML text of an edit's value as one node, with no comment: a change of a key shows as its value
// alone, so the lines written for it hold nothing else.
func valueOfEdit(e domain.SpecEdit) (*yaml.Node, error) {
	doc, err := load([]byte(e.Value))
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: edit %q: the value is not valid YAML: %w", ErrInvalid, e.Key, err)
	case doc == nil:
		return nil, fmt.Errorf("%w: edit %q gives neither a value nor remove: give one", ErrInvalid, e.Key)
	}
	return uncommented(doc.Content[0]), nil
}

// uncommented is n with every comment in it dropped.
func uncommented(n *yaml.Node) *yaml.Node {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		uncommented(c)
	}
	return n
}

// setKey puts val under key in m, in place of what the key holds, or at the end. The comments of what the key held and
// the one on its line go with it: they spoke of a value that is gone.
func setKey(m *yaml.Node, key string, val *yaml.Node) {
	i := keyIndex(m, key)
	if i < 0 {
		m.Content = append(m.Content, str(key), val)
		return
	}
	m.Content[i].LineComment = ""
	m.Content[i+1] = val
}
