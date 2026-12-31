package yamlfile

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// AllowBoxHost joins line to the permissions.hosts of a Box's lines or a saved task by an edit of that key alone, so every other line
// stays as typed. A host listed keeps what it allows and gains line's requests. A line that only reads is written as
// the host alone.
func AllowBoxHost(text []byte, line domain.HostAllow) ([]byte, error) {
	doc, err := load(text)
	if err != nil {
		return nil, err
	}
	hosts := seq(false, nil)
	if listed := listedHosts(doc); listed != nil {
		hosts.Content = slices.Clone(listed.Content)
	}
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
	out, err := yaml.Marshal(hosts)
	if err != nil {
		return nil, fmt.Errorf("the hosts of a Box's lines: %w", err)
	}
	return ApplyEdits(text, []domain.SpecEdit{{Key: "permissions.hosts", Value: string(out)}})
}

func listedHosts(doc *yaml.Node) *yaml.Node {
	if doc == nil || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	perms := value(doc.Content[0], "permissions")
	if perms == nil || perms.Kind != yaml.MappingNode {
		return nil
	}
	if hosts := value(perms, "hosts"); hosts != nil && hosts.Kind == yaml.SequenceNode {
		return hosts
	}
	return nil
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
