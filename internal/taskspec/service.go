// Package taskspec keeps the task specs: one YAML document per spec, versioned. A saved spec is tasks/<slug>.yaml and
// the spec a task started with is task/<id>; only saved specs are live. The text is kept as typed.
package taskspec

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// Store is the calls the service makes on the stored versions of task specs.
type Store interface {
	LatestTaskSpec(ctx context.Context, file string) (domain.SettingsVersion, error)
	TaskSpecVersions(ctx context.Context, file string) ([]domain.SettingsVersion, error)
	SaveTaskSpec(ctx context.Context, w domain.TaskSpecWrite) (domain.SettingsVersion, error)
	LiveTaskSpecs(ctx context.Context) ([]domain.StoredSpec, error)
}

// Parser reads and validates a document as typed, and returns the problems of one it refuses. ParseOwn reads a task's
// own spec, whose prompts are literal text.
type Parser interface {
	Parse(text string) (domain.TaskSpec, error)
	ParseOwn(text string) (domain.OwnSpec, error)
}

type Clock interface{ Now() time.Time }

type Service struct {
	store  Store
	parser Parser
	clock  Clock
}

func New(store Store, parser Parser, clock Clock) *Service {
	return &Service{store: store, parser: parser, clock: clock}
}

// Current is the newest version of the spec in file, or version 0 with no text before the first save. After a delete
// it is the version that deleted, with no text.
func (s *Service) Current(ctx context.Context, file string) (domain.SettingsVersion, error) {
	v, err := s.store.LatestTaskSpec(ctx, file)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("load task spec: %w", err)
	}
	return v, nil
}

// Check parses and validates the document without saving it, and gives the parser's own error for one it refuses.
func (s *Service) Check(text string) (domain.TaskSpec, error) {
	spec, err := s.parser.Parse(text)
	if err != nil {
		return spec, fmt.Errorf("check task spec: %w", err)
	}
	return spec, nil
}

// CheckFile is Check for a saved spec's file, and the own spec parse for a task's own.
func (s *Service) CheckFile(file, text string) error {
	if !strings.HasPrefix(file, domain.OwnSpecDir) {
		_, err := s.Check(text)
		return err
	}
	if _, err := s.parser.ParseOwn(text); err != nil {
		return fmt.Errorf("check task spec: %w", err)
	}
	return nil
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
	live, err := s.Live(ctx)
	if err != nil {
		return err
	}
	var saved []string
	for _, l := range live {
		if other, err := s.parser.Parse(l.Text); err == nil {
			saved = append(saved, string(other.Name))
		}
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

func noSavedTask(name domain.SpecName, saved []string) string {
	msg := fmt.Sprintf("permissions.tasks: no saved task is named %q.", string(name))
	if len(saved) == 0 {
		return msg + " The organisation has no saved task yet."
	}
	return msg + " Saved tasks: " + strings.Join(saved, ", ") + "."
}

// lineOf is the first line of text that holds name, counting from 1 after the permissions.tasks key, or 0 when none does.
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

// Own reads a task's own spec, with its prompts as literal text.
func (s *Service) Own(text string) (domain.OwnSpec, error) {
	spec, err := s.parser.ParseOwn(text)
	if err != nil {
		return spec, fmt.Errorf("check task spec: %w", err)
	}
	return spec, nil
}

// HostLines says how text moves the hosts of version base of the own spec in file, as domain.HostLines does. Text that
// does not read moves none.
func (s *Service) HostLines(ctx context.Context, file string, base int, text string) ([]string, error) {
	before, err := s.VersionText(ctx, file, base)
	if err != nil {
		return nil, err
	}
	was, _ := s.parser.ParseOwn(before)
	now, err := s.parser.ParseOwn(text)
	if err != nil {
		return nil, nil
	}
	return domain.HostLines(was.Hosts, now.Hosts), nil
}

// PermissionsOnly says whether text differs from version base of the own spec in file in its permissions alone.
func (s *Service) PermissionsOnly(ctx context.Context, file string, base int, text string) (bool, error) {
	before, err := s.VersionText(ctx, file, base)
	if err != nil {
		return false, err
	}
	was, errWas := s.parser.ParseOwn(before)
	now, errNow := s.parser.ParseOwn(text)
	if errWas != nil || errNow != nil {
		return false, nil
	}
	was.Forge, now.Forge, was.Hosts, now.Hosts = nil, nil, nil, nil
	return reflect.DeepEqual(was, now), nil
}

// Save stores the document as a new version of the spec in in.File, refusing a base that is not the newest version
// with a *domain.StaleSettingsError. An empty text deletes the spec: it is saved as a version with no text, which
// keeps the history, and Live no longer lists the spec. A text equal to the newest version makes no version.
func (s *Service) Save(ctx context.Context, in domain.TaskSpecSave) (domain.SettingsSaved, error) {
	if err := domain.ValidSpecFile(in.File); err != nil {
		return domain.SettingsSaved{}, err //nolint:wrapcheck // the error names the file
	}
	cur, err := s.Current(ctx, in.File)
	if err != nil {
		return domain.SettingsSaved{}, err
	}
	if cur.N != in.Base {
		return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: cur.N}
	}
	if in.Text != "" {
		if err := s.CheckFile(in.File, in.Text); err != nil {
			return domain.SettingsSaved{}, err
		}
		if err := s.CheckTasks(ctx, in.File, in.Text); err != nil {
			return domain.SettingsSaved{}, err
		}
	}
	if in.Text == cur.Text {
		return domain.SettingsSaved{Version: cur, Unchanged: true}, nil
	}
	v, err := s.store.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: in.File, Base: in.Base, Text: in.Text, Note: in.Note, By: in.By, At: s.clock.Now()})
	if errors.Is(err, domain.ErrStaleSettings) {
		return domain.SettingsSaved{}, s.stale(ctx, in.File, err)
	}
	if err != nil {
		return domain.SettingsSaved{}, fmt.Errorf("save task spec: %w", err)
	}
	return domain.SettingsSaved{Version: v}, nil
}

// SaveAs saves the newest text of task id's own spec as version 1 of the saved task slug, noted as saved from the
// task. A slug with a row, deleted or not, is refused with a *domain.SpecExistsError, a task with no own spec text with
// domain.ErrNoOwnSpec, and text that a saved spec's check refuses with that check's own error. The own spec stays.
func (s *Service) SaveAs(ctx context.Context, id domain.TaskID, slug string, by domain.Person) (domain.SettingsVersion, error) {
	file, err := domain.SavedSpecFile(slug)
	if err != nil {
		return domain.SettingsVersion{}, err //nolint:wrapcheck // the error names the rule
	}
	own, err := s.Current(ctx, domain.OwnSpecFile(id))
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	if own.Text == "" {
		return domain.SettingsVersion{}, fmt.Errorf("task %s: %w", id, domain.ErrNoOwnSpec)
	}
	cur, err := s.Current(ctx, file)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	if cur.N > 0 {
		return domain.SettingsVersion{}, &domain.SpecExistsError{Slug: slug}
	}
	saved, err := s.Save(ctx, domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Text: own.Text, Note: "saved from task " + string(id), By: by}})
	var stale *domain.StaleSettingsError
	if errors.As(err, &stale) {
		return domain.SettingsVersion{}, &domain.SpecExistsError{Slug: slug}
	}
	return saved.Version, err
}

// stale names the newest version when the store refused a stale base, so the person can reload.
func (s *Service) stale(ctx context.Context, file string, err error) error {
	newest, curErr := s.Current(ctx, file)
	if curErr != nil {
		return fmt.Errorf("save task spec: %w", err)
	}
	return &domain.StaleSettingsError{Newest: newest.N}
}

// Live lists the newest version of each saved spec that has not been deleted, by file.
func (s *Service) Live(ctx context.Context) ([]domain.StoredSpec, error) {
	all, err := s.store.LiveTaskSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list task specs: %w", err)
	}
	return slices.DeleteFunc(all, func(o domain.StoredSpec) bool { return o.Text == "" }), nil
}

// DiffFrom is the change from version base of the spec in file, empty before the first save, to text.
func (s *Service) DiffFrom(ctx context.Context, file string, base int, text string) ([]domain.DiffLine, error) {
	before, err := s.VersionText(ctx, file, base)
	if err != nil {
		return nil, err
	}
	return settings.Diff(before, text), nil
}

// VersionText is the text of version base of the spec in file, empty for version 0, and domain.ErrNotFound for a
// version never saved.
func (s *Service) VersionText(ctx context.Context, file string, base int) (string, error) {
	if base == 0 {
		return "", nil
	}
	versions, err := s.store.TaskSpecVersions(ctx, file)
	if err != nil {
		return "", fmt.Errorf("list task spec versions: %w", err)
	}
	i := slices.IndexFunc(versions, func(v domain.SettingsVersion) bool { return v.N == base })
	if i < 0 {
		return "", fmt.Errorf("task spec v%d of %s: %w", base, file, domain.ErrNotFound)
	}
	return versions[i].Text, nil
}

// History lists every version, newest first, each with its diff against the one before.
func (s *Service) History(ctx context.Context, file string) ([]domain.SettingsEntry, error) {
	versions, err := s.store.TaskSpecVersions(ctx, file)
	if err != nil {
		return nil, fmt.Errorf("list task spec versions: %w", err)
	}
	out := make([]domain.SettingsEntry, len(versions))
	for i, v := range versions {
		before := ""
		if i+1 < len(versions) {
			before = versions[i+1].Text
		}
		out[i] = domain.SettingsEntry{SettingsVersion: v, Diff: settings.Diff(before, v.Text)}
	}
	return out, nil
}
