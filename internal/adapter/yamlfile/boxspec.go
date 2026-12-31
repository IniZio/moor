package yamlfile

import (
	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ParseBoxSpec reads a held Box's own lines, box/<key>: permissions.hosts alone, listed as a task spec lists them and
// refused where a task spec's would be. An empty document has no lines.
func ParseBoxSpec(data []byte) (domain.BoxSpec, error) {
	doc, err := load(data)
	if err != nil || doc == nil {
		return domain.BoxSpec{}, err
	}
	w := &walker{}
	spec := domain.BoxSpec{Hosts: w.boxHosts(doc)}
	if len(w.errs) > 0 {
		return domain.BoxSpec{}, w.errs
	}
	return spec, nil
}

func (w *walker) boxHosts(doc *yaml.Node) []domain.HostAllow {
	o := w.object(doc.Content[0], "the file", []string{"permissions"})
	if o == nil {
		return nil
	}
	n, ok := o.get("permissions")
	if !ok || isNull(n) {
		return nil
	}
	p := w.object(n, "permissions", []string{"hosts"})
	if p == nil {
		return nil
	}
	if h, ok := p.get("hosts"); ok {
		return w.repoHosts(h, domain.TaskHostRefusal)
	}
	return nil
}
