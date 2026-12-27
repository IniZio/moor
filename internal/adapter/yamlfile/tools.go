package yamlfile

import (
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

var toolKeys = []string{"name", "run"}

// tools reads the tool servers the tools key of root declares for the agent, at most domain.MaxTools.
func (w *walker) tools(root *object) []domain.Tool {
	n, _ := root.get("tools")
	items := w.list(n, "tools")
	if len(items) > domain.MaxTools {
		w.fail(items[domain.MaxTools], "a repository declares one tool server at most, so remove this second one")
		return nil
	}
	var out []domain.Tool
	for _, item := range items {
		o := w.object(item, "a tool", toolKeys)
		name, okName := w.text(w.required(o, "name"), "the tool's name")
		run, okRun := w.text(w.required(o, "run"), "the tool's run line")
		if !okName || !okRun {
			continue
		}
		t := domain.Tool{Name: name, Run: run}
		if err := domain.CheckTool(t); err != nil {
			w.fail(item, "%s", strings.TrimPrefix(err.Error(), domain.ErrBadSettings.Error()+": "))
			continue
		}
		out = append(out, t)
	}
	return out
}
