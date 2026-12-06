package yamlfile

import (
	"bytes"
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// AllowRepoHost adds entry for host to a repo spec's hosts and keeps the rest of the document as typed, but for the
// secret key a stored spec's secrets blocks may hold. * adds the
// host alone, which allows reads. Another entry goes on the host's list, and a host listed alone keeps its reads
// beside it.
func AllowRepoHost(text []byte, host domain.HostPort, entry string) ([]byte, error) {
	entry, err := normalEntry(entry)
	if err != nil {
		return nil, err
	}
	_, text, err = ReadRepoSpec(text)
	if err != nil {
		return nil, err
	}
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	if doc == nil || doc.Content[0].Kind != yaml.MappingNode {
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping()}}
	}
	root := doc.Content[0]
	hosts := value(root, "hosts")
	if hosts == nil || hosts.Kind != yaml.SequenceNode {
		drop(root, "hosts")
		hosts = seq(false, nil)
		root.Content = append(root.Content, str("hosts"), hosts)
	}
	hosts.Style = 0
	allowOn(hosts, host, entry)
	out, err := encode(doc)
	if err != nil {
		return nil, err
	}
	if _, err := ParseRepoSpec(out); err != nil {
		return nil, fmt.Errorf("%w: the settings with the host do not read back: %w", ErrInvalid, err)
	}
	return out, nil
}

// normalEntry is entry as the parser prints it, or * as it is.
func normalEntry(entry string) (string, error) {
	if entry == domain.AnyText {
		return entry, nil
	}
	e, err := domain.ParseEntry(entry)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return e.String(), nil
}

func encode(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("render the repository settings: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("render the repository settings: %w", err)
	}
	return buf.Bytes(), nil
}

// allowOn adds entry for host to the hosts list.
func allowOn(hosts *yaml.Node, host domain.HostPort, entry string) {
	i := slices.IndexFunc(hosts.Content, func(item *yaml.Node) bool { return hostOfItem(item) == host })
	switch {
	case i < 0 && entry == domain.AnyText:
		hosts.Content = append(hosts.Content, str(host.String()))
	case i < 0:
		hosts.Content = append(hosts.Content, mapping(str(host.String()), seq(true, []string{entry})))
	case entry == domain.AnyText:
	case hosts.Content[i].Kind == yaml.ScalarNode:
		var reads []string
		for _, e := range domain.DefaultHostAllow() {
			reads = append(reads, e.String())
		}
		hosts.Content[i] = mapping(str(hosts.Content[i].Value), seq(true, append(reads, entry)))
	case !hasItem(hosts.Content[i].Content[1], entry):
		list := hosts.Content[i].Content[1]
		list.Content = append(list.Content, str(entry))
	}
}

// hostOfItem is the host a hosts item names: the item itself, or the key of a one-key mapping.
func hostOfItem(item *yaml.Node) domain.HostPort {
	key := item
	if item.Kind == yaml.MappingNode && len(item.Content) == 2 {
		key = item.Content[0]
	}
	hp, _ := domain.ParseHostPort(key.Value)
	return hp
}

func value(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func drop(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i:i], m.Content[i+2:]...)
			return
		}
	}
}

func hasItem(list *yaml.Node, text string) bool {
	for _, n := range list.Content {
		if n.Value == text {
			return true
		}
	}
	return false
}
