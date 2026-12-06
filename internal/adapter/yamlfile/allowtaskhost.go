package yamlfile

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// AllowTaskHost joins line to the permissions.hosts of a task spec, saved or a task's own, and keeps the rest of the
// document as typed. A host the spec lists keeps what it allows and gains line's requests. A line that only reads is
// written as the host alone.
func AllowTaskHost(text []byte, line domain.HostAllow) ([]byte, error) {
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	if doc == nil || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: a saved task is a mapping", ErrInvalid)
	}
	perms := value(doc.Content[0], "permissions")
	if perms == nil || perms.Kind != yaml.MappingNode {
		drop(doc.Content[0], "permissions")
		perms = mapping()
		doc.Content[0].Content = append(doc.Content[0].Content, str("permissions"), perms)
	}
	perms.Style = 0
	hosts := value(perms, "hosts")
	if hosts == nil || hosts.Kind != yaml.SequenceNode {
		drop(perms, "hosts")
		hosts = seq(false, nil)
		perms.Content = append(perms.Content, str("hosts"), hosts)
	}
	hosts.Style = 0
	i := slices.IndexFunc(hosts.Content, func(item *yaml.Node) bool { return hostOfItem(item) == line.Host })
	if i < 0 {
		hosts.Content = append(hosts.Content, hostItem(line))
	} else {
		was, err := itemAllows(hosts.Content[i], line.Host)
		if err != nil {
			return nil, err
		}
		hosts.Content[i] = hostItem(was.Joined(line))
	}
	return encode(doc)
}

// itemAllows is what a hosts item allows: reads for a host alone, else its entries.
func itemAllows(item *yaml.Node, host domain.HostPort) (domain.HostAllow, error) {
	if item.Kind == yaml.ScalarNode {
		return domain.HostAllow{Host: host, Allow: domain.DefaultHostAllow()}, nil
	}
	out := domain.HostAllow{Host: host}
	for _, n := range item.Content[1].Content {
		e, err := domain.ParseEntry(n.Value)
		if err != nil {
			return domain.HostAllow{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		out.Allow = append(out.Allow, e)
	}
	return out, nil
}

func hostItem(h domain.HostAllow) *yaml.Node {
	if h.Alone() {
		return str(h.Host.String())
	}
	entries := make([]string, len(h.Allow))
	for i, e := range h.Allow {
		entries[i] = e.String()
	}
	return mapping(str(h.Host.String()), seq(true, entries))
}
