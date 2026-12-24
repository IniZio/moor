package web

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// savedTaskFile is the file of the saved task that ref names. It reads ref as a slug first, then as a saved task's name
// exactly, then as a name without case when one saved task matches. When none does it gives the refusal, which lists the
// saved tasks' names, and when two match without case it gives the refusal that lists both.
func (s *server) savedTaskFile(ctx context.Context, ref string) (file, refusal string, err error) {
	ref = strings.TrimSpace(ref)
	slugFile, slugErr := domain.SavedSpecFile(ref)
	if s.deps.Specs == nil {
		if slugErr != nil {
			return "", fmt.Sprintf("no saved task is named %q\n", ref), nil
		}
		return slugFile, "", nil
	}
	files, err := s.deps.Specs.TaskSpecs(ctx)
	if err != nil {
		return "", "", fmt.Errorf("saved tasks: %w", err)
	}
	files = slices.DeleteFunc(files, func(f domain.SpecFile) bool { return !strings.HasPrefix(f.File, domain.SavedSpecDir) })
	if slugErr == nil && slices.ContainsFunc(files, func(f domain.SpecFile) bool { return f.File == slugFile }) {
		return slugFile, "", nil
	}
	named := slices.DeleteFunc(slices.Clone(files), func(f domain.SpecFile) bool { return !f.Valid() })
	if hit := matching(named, func(n string) bool { return n == ref }); len(hit) == 1 {
		return hit[0].File, "", nil
	}
	switch hit := matching(named, func(n string) bool { return strings.EqualFold(n, ref) }); len(hit) {
	case 0:
		return "", noSavedTask(ref, named), nil
	case 1:
		return hit[0].File, "", nil
	default:
		return "", fmt.Sprintf("%q names more than one saved task: %s. Give the name as it is written, or the slug.\n", ref, savedNames(hit)), nil
	}
}

func matching(files []domain.SpecFile, is func(name string) bool) []domain.SpecFile {
	return slices.DeleteFunc(slices.Clone(files), func(f domain.SpecFile) bool { return !is(string(f.Spec.Name)) })
}

func noSavedTask(ref string, saved []domain.SpecFile) string {
	if len(saved) == 0 {
		return fmt.Sprintf("no saved task is named %q. The organisation has no saved task yet.\n", ref)
	}
	return fmt.Sprintf("no saved task is named %q. Saved tasks: %s.\n", ref, savedNames(saved))
}

func savedNames(files []domain.SpecFile) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = string(f.Spec.Name)
	}
	return strings.Join(names, ", ")
}
