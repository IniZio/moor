package yamlfile

import (
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// startableTasks reads permissions.tasks of p: the names of saved tasks, each once. Whether each is a saved task is for
// the save to check, which knows the organisation's saved tasks.
func (w *walker) startableTasks(p *object) []domain.SpecName {
	n, ok := p.get("tasks")
	if !ok || isNull(n) {
		return nil
	}
	var out []domain.SpecName
	for _, item := range w.list(n, "permissions.tasks") {
		out = w.startableName(out, item)
	}
	return out
}

func (w *walker) startableName(out []domain.SpecName, item *yaml.Node) []domain.SpecName {
	text, ok := w.text(item, "a name in permissions.tasks")
	if !ok {
		return out
	}
	name, err := domain.ParseSpecName(text)
	switch {
	case err != nil:
		w.fail(item, "permissions.tasks: %v", err)
	case slices.Contains(out, name):
		w.fail(item, "permissions.tasks lists %q twice", text)
	default:
		out = append(out, name)
	}
	return out
}
