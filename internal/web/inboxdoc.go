package web

import "github.com/IniZio/moor/internal/domain"

// specNoun names a kind of spec proposal in the lines that say what an item or a push is about. A task's own spec reads
// as a saved task, as it always has there.
func specNoun(k domain.SpecKind) string {
	switch k {
	case domain.RepoSpecKind:
		return "repository settings"
	case domain.SavedTaskKind, domain.TaskSpecKind:
	}
	return "saved task"
}
