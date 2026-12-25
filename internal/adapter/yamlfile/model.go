package yamlfile

import "github.com/IniZio/moor/internal/domain"

// model reads the optional model key: a model name the agent harness names takes as it stands.
func (w *walker) model(o *object, harness string) string {
	n, ok := o.get("model")
	if !ok {
		return ""
	}
	text, ok := w.text(n, "model")
	if !ok {
		return ""
	}
	if harness == "" {
		w.fail(n, "a task that names a model names its agent too: a model name belongs to one agent")
	}
	if _, err := domain.ParseModel(text); err != nil {
		w.fail(n, "%v", err)
	}
	return text
}
