package taskspec_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

const (
	specA = "name: Review\non:\n  workflow_dispatch: {}\nprompt: Review it.\n"
	specB = "name: Review\non:\n  workflow_dispatch: {}\nprompt: Review it twice.\n"
	file  = "tasks/review.yaml"
)

type memStore struct {
	saved  map[string][]domain.SettingsVersion
	writes int
}

func (m *memStore) LatestTaskSpec(_ context.Context, f string) (domain.SettingsVersion, error) {
	vs := m.saved[f]
	if len(vs) == 0 {
		return domain.SettingsVersion{}, domain.ErrNotFound
	}
	return vs[len(vs)-1], nil
}

func (m *memStore) TaskSpecVersions(_ context.Context, f string) ([]domain.SettingsVersion, error) {
	vs := slices.Clone(m.saved[f])
	slices.Reverse(vs)
	return vs, nil
}

func (m *memStore) SaveTaskSpec(_ context.Context, w domain.TaskSpecWrite) (domain.SettingsVersion, error) {
	if len(m.saved[w.File]) != w.Base {
		return domain.SettingsVersion{}, domain.ErrStaleSettings
	}
	v := domain.SettingsVersion{N: w.Base + 1, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}
	m.saved[w.File] = append(m.saved[w.File], v)
	m.writes++
	return v, nil
}

func (m *memStore) LiveTaskSpecs(context.Context) ([]domain.StoredSpec, error) {
	var out []domain.StoredSpec
	for f, vs := range m.saved {
		if strings.HasPrefix(f, "tasks/") {
			out = append(out, domain.StoredSpec{File: f, SettingsVersion: vs[len(vs)-1]})
		}
	}
	slices.SortFunc(out, func(a, b domain.StoredSpec) int { return strings.Compare(a.File, b.File) })
	return out, nil
}

type parser struct{}

func (parser) Parse(text string) (domain.TaskSpec, error) {
	spec, err := yamlfile.ParseTaskSpec([]byte(text))
	if err != nil {
		return spec, err //nolint:wrapcheck // the test compares the parser's own message
	}
	return spec, nil
}

func (parser) ParseOwn(text string) (domain.OwnSpec, error) {
	spec, err := yamlfile.ParseOwnSpec([]byte(text))
	if err != nil {
		return spec, err //nolint:wrapcheck // the test compares the parser's own message
	}
	return spec, nil
}

type clock struct{}

func (clock) Now() time.Time { return time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC) }

func fixture() (*taskspec.Service, *memStore) {
	m := &memStore{saved: map[string][]domain.SettingsVersion{}}
	return taskspec.New(m, parser{}, clock{}), m
}

func save(s *taskspec.Service, f string, base int, text string) (domain.SettingsSaved, error) {
	saved, err := s.Save(context.Background(), domain.TaskSpecSave{File: f, SettingsSave: domain.SettingsSave{Base: base, Text: text, By: "mia"}})
	if err != nil {
		return saved, fmt.Errorf("save: %w", err)
	}
	return saved, nil
}

func mustSave(t *testing.T, s *taskspec.Service, f string, base int, text string) {
	t.Helper()
	if _, err := save(s, f, base, text); err != nil {
		t.Fatalf("save %s on base %d: %v", f, base, err)
	}
}

func TestCheckGivesTheParsersOwnMessage(t *testing.T) {
	s, _ := fixture()
	_, wantYAML := yamlfile.ParseTaskSpec([]byte("name: [\n"))
	_, wantSpec := yamlfile.ParseTaskSpec([]byte("name: Review\non:\n  workflow_dispatch: {}\nprompt: \"\"\n"))
	if wantYAML == nil || wantSpec == nil {
		t.Fatal("the parser accepted a document these cases need it to refuse")
	}
	for text, want := range map[string]error{"name: [\n": wantYAML, "name: Review\non:\n  workflow_dispatch: {}\nprompt: \"\"\n": wantSpec} {
		if _, err := s.Check(text); err == nil || !strings.Contains(err.Error(), want.Error()) {
			t.Errorf("check %q: %v, want the parser's %q", text, err, want)
		}
	}
	if spec, err := s.Check(specA); err != nil || spec.Name != "Review" {
		t.Fatalf("check of a valid spec: %+v, %v", spec, err)
	}
}

func TestSaveValidatesBeforeWriting(t *testing.T) {
	s, m := fixture()
	if _, err := save(s, file, 0, "name: [\n"); err == nil {
		t.Fatal("an invalid document was saved")
	}
	if m.writes != 0 {
		t.Fatalf("an invalid document reached the store %d times", m.writes)
	}
	got, err := save(s, file, 0, specA)
	if err != nil || got.Version.N != 1 || got.Version.SavedBy != "mia" || got.Version.SavedAt.IsZero() {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestAFileWithNoSpecIsVersionZero(t *testing.T) {
	s, _ := fixture()
	if cur, err := s.Current(context.Background(), file); err != nil || cur.N != 0 || cur.Text != "" {
		t.Fatalf("%+v, %v", cur, err)
	}
}

func TestASaveOnAnOlderBaseIsRefusedWithTheNewest(t *testing.T) {
	s, _ := fixture()
	mustSave(t, s, file, 0, specA)
	mustSave(t, s, file, 1, specB)
	_, err := save(s, file, 1, specA)
	var stale *domain.StaleSettingsError
	if !errors.As(err, &stale) || stale.Newest != 2 || !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("got %v, want a stale refusal naming v2", err)
	}
}

func TestSavingTheSameTextMakesNoVersion(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, file, 0, specA)
	got, err := save(s, file, 1, specA)
	if err != nil || !got.Unchanged || got.Version.N != 1 || m.writes != 1 {
		t.Fatalf("%+v, %v, %d writes", got, err, m.writes)
	}
}

func TestAnEmptyTextDeletesTheSpec(t *testing.T) {
	ctx := context.Background()
	s, _ := fixture()
	mustSave(t, s, file, 0, specA)
	mustSave(t, s, "tasks/keep.yaml", 0, specB)
	mustSave(t, s, file, 1, "")
	if cur, err := s.Current(ctx, file); err != nil || cur.N != 2 || cur.Text != "" {
		t.Fatalf("after delete %+v, %v", cur, err)
	}
	live, err := s.Live(ctx)
	if err != nil || len(live) != 1 || live[0].File != "tasks/keep.yaml" {
		t.Fatalf("live %+v, %v", live, err)
	}
	if got, err := save(s, "tasks/never.yaml", 0, ""); err != nil || !got.Unchanged {
		t.Fatalf("deleting a spec that was never saved: %+v, %v", got, err)
	}
	mustSave(t, s, file, 2, specB)
	if live, _ := s.Live(ctx); len(live) != 2 {
		t.Fatalf("a spec saved again after its delete is not live: %+v", live)
	}
}

func TestLiveIsTheNewestVersionOfEachSavedSpec(t *testing.T) {
	s, _ := fixture()
	mustSave(t, s, file, 0, specA)
	mustSave(t, s, file, 1, specB)
	mustSave(t, s, "task/t-1", 0, specA)
	live, err := s.Live(context.Background())
	if err != nil || len(live) != 1 || live[0].File != file || live[0].N != 2 || live[0].Text != specB {
		t.Fatalf("live %+v, %v", live, err)
	}
}

func TestATasksOwnSpecIsSavedWithItsPromptAsLiteralText(t *testing.T) {
	s, m := fixture()
	text := domain.OwnSpecText(domain.OwnSpecForm{Prompt: "use ${{ env.X }} and ${{ not closed"})
	mustSave(t, s, "task/t-1", 0, text)
	if got := m.saved["task/t-1"]; len(got) != 1 || got[0].Text != text {
		t.Fatalf("stored %+v, want the text as typed", got)
	}
	if _, err := save(s, file, 0, text); err == nil {
		t.Fatal("a saved spec with an unsupported expression was stored")
	}
}

func TestAFileThatIsNeitherSavedNorATasksOwnIsRefused(t *testing.T) {
	s, m := fixture()
	for _, f := range []string{"", "review.yaml", "tasks/", "tasks/a/b.yaml", "task/", "tasks/review.md"} {
		if _, err := save(s, f, 0, specA); !errors.Is(err, domain.ErrBadTaskSpec) {
			t.Errorf("save to %q: %v, want ErrBadTaskSpec", f, err)
		}
	}
	if m.writes != 0 {
		t.Fatalf("%d writes", m.writes)
	}
}

func TestHistoryAndDiffFromReadTheVersions(t *testing.T) {
	ctx := context.Background()
	s, _ := fixture()
	mustSave(t, s, file, 0, specA)
	mustSave(t, s, file, 1, specB)
	h, err := s.History(ctx, file)
	if err != nil || len(h) != 2 || h[0].N != 2 || h[1].N != 1 || len(h[1].Diff) == 0 {
		t.Fatalf("%+v, %v", h, err)
	}
	diff, err := s.DiffFrom(ctx, file, 1, specB)
	if err != nil || len(diff) == 0 {
		t.Fatalf("diff %+v, %v", diff, err)
	}
	if _, err := s.DiffFrom(ctx, file, 9, specB); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("diff from a version that does not exist: %v", err)
	}
}
