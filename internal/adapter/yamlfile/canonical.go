package yamlfile

import (
	"cmp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// freeOrder is how moor reads a place in a repository's settings whose order it never reads: a list it reads as a set,
// or a mapping whose keys are fields, each read by its name, written in the order of fields.
type freeOrder struct {
	set    bool
	fields []string
}

// orderFree are the places of a repository's settings whose order moor never reads, by dotted path, a * standing for
// any name. read is the read set, a secret's hosts are the hosts one rule covers, and the others are mappings of fields.
// Every other list and mapping keeps its order, as moor reads it in order: each item of hosts and each secret is a rule,
// and the first rule that covers a host decides it; the order of etc_hosts, allow, ask, env and forge is kept as written,
// as nothing here says moor never reads it.
var orderFree = map[string]freeOrder{
	"read":                {set: true},
	"secrets.*.hosts":     {set: true},
	"secrets.*":           {fields: repoSecretKeys},
	"secrets.*.send":      {fields: []string{"header", "form", "basic_user"}},
	"slack":               {fields: []string{"channel", "default"}},
	"prompts":             {fields: []string{"permissions"}},
	"prompts.permissions": {fields: []string{"forge"}},
}

// RepoSpecValues are the keys a repository spec sets, each its key and value written the one way the settings encoder
// writes them: block style, no comment, no anchor, and each order moor never reads sorted. Two texts that set a key to
// the same value give it the same text, whatever form, style or free order each was written in. A stored spec's
// secret: stored is left out, as the settings reader leaves it out.
func RepoSpecValues(text []byte) (map[string]string, error) {
	_, text, err := ReadRepoSpec(text)
	if err != nil {
		return nil, err
	}
	doc, err := load(text)
	if err != nil || doc == nil || isNull(doc.Content[0]) {
		return map[string]string{}, err
	}
	root := doc.Content[0]
	out := map[string]string{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i].Value
		enc, err := encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping(str(key), canonical(root.Content[i+1], []string{key}))}})
		if err != nil {
			return nil, err
		}
		out[key] = string(enc)
	}
	return out, nil
}

// canonical is a copy of n, at path in the settings, as RepoSpecValues writes it.
func canonical(n *yaml.Node, path []string) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	c := &yaml.Node{Kind: n.Kind, Tag: n.Tag, Value: n.Value}
	order := orderAt(path)
	switch n.Kind {
	case yaml.MappingNode:
		c.Content = canonicalPairs(n.Content, path, order.fields)
	case yaml.SequenceNode:
		for _, item := range n.Content {
			c.Content = append(c.Content, canonical(item, path))
		}
		if order.set {
			slices.SortStableFunc(c.Content, func(a, b *yaml.Node) int { return cmp.Compare(nodeText(a), nodeText(b)) })
		}
	case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
	}
	return c
}

// canonicalPairs are the keys and values of a mapping at path, each value made canonical, in the order of fields when the
// mapping's keys are fields.
func canonicalPairs(content []*yaml.Node, path []string, fields []string) []*yaml.Node {
	type pair struct{ k, v *yaml.Node }
	var pairs []pair
	for i := 0; i+1 < len(content); i += 2 {
		k := canonical(content[i], path)
		pairs = append(pairs, pair{k, canonical(content[i+1], append(slices.Clone(path), k.Value))})
	}
	if fields != nil {
		slices.SortStableFunc(pairs, func(a, b pair) int { return fieldIndex(fields, a.k.Value) - fieldIndex(fields, b.k.Value) })
	}
	out := make([]*yaml.Node, 0, len(content))
	for _, p := range pairs {
		out = append(out, p.k, p.v)
	}
	return out
}

// fieldIndex is where the field key goes among fields; a field not among them is refused by the reader before this.
func fieldIndex(fields []string, key string) int {
	if i := slices.Index(fields, key); i >= 0 {
		return i
	}
	return len(fields)
}

// orderAt is the order of the place at path moor never reads, or the zero one when it reads its order.
func orderAt(path []string) freeOrder {
	for pattern, order := range orderFree {
		if matchesPath(strings.Split(pattern, "."), path) {
			return order
		}
	}
	return freeOrder{}
}

func matchesPath(pattern, path []string) bool {
	if len(pattern) != len(path) {
		return false
	}
	for i, seg := range pattern {
		if seg != "*" && seg != path[i] {
			return false
		}
	}
	return true
}

// nodeText is the text the encoder writes for n, to sort the items of a set by.
func nodeText(n *yaml.Node) string {
	out, err := encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{n}})
	if err != nil {
		return ""
	}
	return string(out)
}
