package yamlfile

import (
	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// prompts reads the prompts key of a repository spec: permissions.forge, the GitHub access a prompt started on the
// repository starts with. It names only ".", the repository the prompt starts on, and takes no push_default: a push
// to the default branch is for a task spec to grant.
func (w *walker) prompts(root *object) domain.RepoPrompts {
	var out domain.RepoPrompts
	n, ok := root.get("prompts")
	if !ok || isNull(n) {
		return out
	}
	o := w.object(n, "prompts", []string{"permissions"})
	if o == nil {
		return out
	}
	p, ok := o.get("permissions")
	if !ok || isNull(p) {
		return out
	}
	perms := w.object(p, "prompts.permissions", []string{"forge"})
	if perms == nil {
		return out
	}
	if f, ok := perms.get("forge"); ok && !isNull(f) {
		out.Forge = w.promptForge(f)
	}
	return out
}

// promptForge reads prompts.permissions.forge, a map of "." to its actions.
func (w *walker) promptForge(f *yaml.Node) []domain.ForgeGrant {
	if f.Kind != yaml.MappingNode {
		w.fail(f, "prompts.permissions.forge is a map from \".\" to its actions: forge: {\".\": [read]}")
		return nil
	}
	named := true
	for i := 0; i+1 < len(f.Content); i += 2 {
		if key := f.Content[i]; key.Value != "." {
			w.fail(key, "prompts.permissions.forge may name only \".\", the repository a prompt starts on.")
			named = false
		}
	}
	if !named {
		return nil
	}
	return w.forge(f)
}
