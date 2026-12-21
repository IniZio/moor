package taskspec

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// CheckSaved is CheckFile, then CheckTasks: what a save of text to file must pass.
func (s *Service) CheckSaved(ctx context.Context, file, text string) error {
	if err := s.CheckFile(file, text); err != nil {
		return err
	}
	return s.CheckTasks(ctx, file, text)
}

// CheckTasks refuses text, a saved spec's, when its permissions.tasks names a task that is no saved task of the
// organisation, with one problem for each name. A task's own spec, which no saved task starts from, is not checked.
func (s *Service) CheckTasks(ctx context.Context, file, text string) error {
	if strings.HasPrefix(file, domain.OwnSpecDir) {
		return nil
	}
	spec, err := s.parser.Parse(text)
	if err != nil || len(spec.Tasks) == 0 {
		return nil
	}
	saved, err := s.savedNames(ctx)
	if err != nil {
		return err
	}
	var problems []domain.SettingsProblem
	for _, name := range spec.Tasks {
		if !slices.Contains(saved, string(name)) {
			problems = append(problems, domain.SettingsProblem{Line: lineOf(text, string(name)), Message: noSavedTask(name, saved)})
		}
	}
	if len(problems) > 0 {
		return &domain.InvalidSettingsError{Problems: problems}
	}
	return nil
}

// savedNames are the names of the saved tasks that have not been deleted.
func (s *Service) savedNames(ctx context.Context) ([]string, error) {
	live, err := s.Live(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, l := range live {
		if other, err := s.parser.Parse(l.Text); err == nil {
			names = append(names, string(other.Name))
		}
	}
	return names, nil
}

func noSavedTask(name domain.SpecName, saved []string) string {
	msg := fmt.Sprintf("permissions.tasks: no saved task is named %q.", string(name))
	if len(saved) == 0 {
		return msg + " The organisation has no saved task yet."
	}
	return msg + " Saved tasks: " + strings.Join(saved, ", ") + "."
}

// lineOf is the first line of text that holds name after the permissions.tasks key, counting from 1, or 0 for none.
func lineOf(text, name string) int {
	after := false
	for i, line := range strings.Split(text, "\n") {
		after = after || strings.Contains(line, "tasks:")
		if after && strings.Contains(line, name) {
			return i + 1
		}
	}
	return 0
}
