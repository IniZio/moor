package yamlfile

import (
	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// ParseBoxSpec reads a held Box's own lines, box/<key>: permissions.hosts and permissions.forge alone, written as a task
// spec writes them and refused where a task spec's would be. An empty document has no lines.
func ParseBoxSpec(data []byte) (domain.BoxSpec, error) {
	doc, err := load(data)
	if err != nil || doc == nil {
		return domain.BoxSpec{}, err
	}
	w := &walker{}
	spec := w.boxSpec(doc)
	if len(w.errs) > 0 {
		return domain.BoxSpec{}, w.errs
	}
	return spec, nil
}

func (w *walker) boxSpec(doc *yaml.Node) domain.BoxSpec {
	o := w.object(doc.Content[0], "the file", []string{"permissions"})
	if o == nil {
		return domain.BoxSpec{}
	}
	n, ok := o.get("permissions")
	if !ok || isNull(n) {
		return domain.BoxSpec{}
	}
	p := w.object(n, "permissions", []string{"forge", "hosts"})
	if p == nil {
		return domain.BoxSpec{}
	}
	var spec domain.BoxSpec
	if h, ok := p.get("hosts"); ok {
		spec.Hosts = w.repoHosts(h, domain.TaskHostRefusal)
	}
	spec.Forge, _ = w.forgeKey(p)
	return spec
}
