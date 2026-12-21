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
		return spec, fmt.Errorf("parse own spec: %w", err)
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

type racingStore struct {
	*memStore
	rival string
}

// SaveTaskSpec lets another replica save rival to the file first, as one does between this replica's read and write.
func (r *racingStore) SaveTaskSpec(ctx context.Context, w domain.TaskSpecWrite) (domain.SettingsVersion, error) {
	if strings.HasPrefix(w.File, domain.SavedSpecDir) {
		r.saved[w.File] = append(r.saved[w.File], domain.SettingsVersion{N: 1, Text: r.rival, SavedBy: "noor"})
	}
	return r.memStore.SaveTaskSpec(ctx, w)
}

func saveAs(s *taskspec.Service, id domain.TaskID, slug string) (domain.SettingsVersion, error) {
	v, err := s.SaveAs(context.Background(), id, slug, "mia")
	if err != nil {
		return v, fmt.Errorf("save as: %w", err)
	}
	return v, nil
}

func TestSaveAsCopiesTheNewestTextOfATasksOwnSpecAsVersionOne(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, "task/41", 0, specA)
	mustSave(t, s, "task/41", 1, specB)
	v, err := saveAs(s, "41", "review")
	if err != nil {
		t.Fatal(err)
	}
	if v.N != 1 || v.Text != specB || v.Note != "saved from task 41" || v.SavedBy != "mia" {
		t.Fatalf("saved %+v, want v1 of the newest text, noted and by mia", v)
	}
	if got := m.saved[file]; len(got) != 1 || got[0] != v {
		t.Fatalf("stored %+v", got)
	}
	if len(m.saved["task/41"]) != 2 {
		t.Fatalf("the task's own spec changed: %+v", m.saved["task/41"])
	}
	if live, _ := s.Live(context.Background()); len(live) != 1 || live[0].File != file {
		t.Fatalf("live %+v, want the saved task listed", live)
	}
}

func TestSaveAsRefusesASlugThatHasARowAndNamesIt(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, "task/41", 0, specA)
	mustSave(t, s, file, 0, specB)
	var taken *domain.SpecExistsError
	if _, err := saveAs(s, "41", "review"); !errors.As(err, &taken) || taken.Slug != "review" {
		t.Fatalf("a slug with a version: %v, want the slug named as taken", err)
	}
	mustSave(t, s, file, 1, "")
	if _, err := saveAs(s, "41", "review"); !errors.As(err, &taken) {
		t.Fatalf("a deleted slug keeps its row: %v", err)
	}
	if len(m.saved[file]) != 2 || m.saved[file][0].Text != specB {
		t.Fatalf("stored %+v, want the old versions as they were", m.saved[file])
	}
}

func TestSaveAsLosingTheSlugToAnotherReplicaIsRefusedAsTaken(t *testing.T) {
	m := &memStore{saved: map[string][]domain.SettingsVersion{}}
	s := taskspec.New(&racingStore{memStore: m, rival: specB}, parser{}, clock{})
	mustSave(t, s, "task/41", 0, specA)
	var taken *domain.SpecExistsError
	if _, err := saveAs(s, "41", "review"); !errors.As(err, &taken) || taken.Slug != "review" {
		t.Fatalf("%v, want the slug named as taken", err)
	}
	if got := m.saved[file]; len(got) != 1 || got[0].Text != specB {
		t.Fatalf("stored %+v, want the other replica's version alone", got)
	}
}

func TestSaveAsRefusesTextOnlyAnOwnSpecAllowsAndSavesNothing(t *testing.T) {
	s, m := fixture()
	text := domain.OwnSpecText(domain.OwnSpecForm{Prompt: "say ${{ not closed"})
	mustSave(t, s, "task/41", 0, text)
	_, err := saveAs(s, "41", "review")
	if err == nil || !strings.Contains(err.Error(), "not closed with }}") {
		t.Fatalf("%v, want the template check's own words", err)
	}
	if len(m.saved[file]) != 0 {
		t.Fatalf("stored %+v, want nothing", m.saved[file])
	}
	if got := m.saved["task/41"]; len(got) != 1 || got[0].Text != text {
		t.Fatalf("the task's own spec was rewritten: %+v", got)
	}
}

func TestSaveAsOfATaskWithNoStoredSpecIsRefused(t *testing.T) {
	s, m := fixture()
	if _, err := saveAs(s, "41", "review"); !errors.Is(err, domain.ErrNoOwnSpec) {
		t.Fatalf("a task started before own specs: %v", err)
	}
	mustSave(t, s, "task/42", 0, specA)
	mustSave(t, s, "task/42", 1, "")
	if _, err := saveAs(s, "42", "review"); !errors.Is(err, domain.ErrNoOwnSpec) {
		t.Fatalf("an own spec with no text: %v", err)
	}
	if len(m.saved[file]) != 0 {
		t.Fatalf("stored %+v", m.saved[file])
	}
}

func TestSaveAsTakesLowercaseLettersDigitsAndDashesOnly(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, "task/41", 0, specA)
	for _, slug := range []string{"", "Review", "re view", "re_view", "a/b", "review.yaml", "révue", "../x"} {
		if _, err := saveAs(s, "41", slug); !errors.Is(err, domain.ErrBadTaskSpec) {
			t.Errorf("slug %q: %v, want ErrBadTaskSpec", slug, err)
		}
	}
	if len(m.saved) != 1 {
		t.Fatalf("stored %+v, want only the task's own spec", m.saved)
	}
	for _, slug := range []string{"review", "pr-review-2", "7"} {
		if _, err := saveAs(s, "41", slug); err != nil {
			t.Errorf("slug %q: %v", slug, err)
		}
	}
}

const (
	mergeBase  = "name: Review\nrepositories:\n  - example-org/shop-web\n  - example-org/shop-api\non:\n  workflow_dispatch: {}\nprompt: Review it.\n"
	mergeNoAPI = "name: Review\nrepositories:\n  - example-org/shop-web\non:\n  workflow_dispatch: {}\nprompt: Review it.\n"
	mergeTwice = "name: Review\nrepositories:\n  - example-org/shop-web\n  - example-org/shop-api\non:\n  workflow_dispatch: {}\nprompt: Review it twice.\n"
	mergeBoth  = "name: Review\nrepositories:\n  - example-org/shop-web\non:\n  workflow_dispatch: {}\nprompt: Review it twice.\n"
	mergeOther = "name: Review\nrepositories:\n  - example-org/shop-web\n  - example-org/shop-api\non:\n  workflow_dispatch: {}\nprompt: Review it once.\n"
)

func saveMerging(s *taskspec.Service, base int, text, note string) (domain.SettingsSaved, error) {
	saved, err := s.Save(context.Background(), domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Base: base, Text: text, Note: note, By: "mia"}, Merge: true})
	if err != nil {
		return saved, fmt.Errorf("save: %w", err)
	}
	return saved, nil
}

func TestADraftOnAnOlderBaseIsMergedOntoTheNewestWhenTheChangesAreApart(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, file, 0, mergeBase)
	mustSave(t, s, file, 1, mergeNoAPI)
	got, err := saveMerging(s, 1, mergeTwice, "from Try #1")
	if err != nil || got.Version.N != 3 || got.MergedOnto != 2 || got.Version.Text != mergeBoth {
		t.Fatalf("got %+v, %v; want v3 with both changes merged onto v2", got, err)
	}
	if note := got.Version.Note; !strings.Contains(note, "from Try #1") || !strings.Contains(note, "merged onto v2") {
		t.Errorf("the note is %q, want the person's note and that it merged onto v2", note)
	}
	if cur, _ := s.Current(context.Background(), file); cur.N != 3 || cur.Text != mergeBoth || m.writes != 3 {
		t.Errorf("the newest is v%d %q after %d writes", cur.N, cur.Text, m.writes)
	}
}

func TestADraftThatChangesTheSameLineAsTheNewestIsRefusedAsStale(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, file, 0, mergeBase)
	mustSave(t, s, file, 1, mergeOther)
	_, err := saveMerging(s, 1, mergeTwice, "")
	var stale *domain.StaleSettingsError
	if !errors.As(err, &stale) || stale.Newest != 2 {
		t.Fatalf("got %v, want a stale refusal naming v2", err)
	}
	if cur, _ := s.Current(context.Background(), file); cur.N != 2 || m.writes != 2 {
		t.Errorf("the newest is v%d after %d writes, want v2 and the two earlier writes", cur.N, m.writes)
	}
}

func TestAMergedTextThatFailsTheChecksIsRefusedAsStaleAndNothingIsSaved(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, file, 0, specA)
	mustSave(t, s, file, 1, specA+"harness: claude\n")
	draft := "name: Review\nharness: grok\non:\n  workflow_dispatch: {}\nprompt: Review it.\n"
	if _, err := s.Check(draft); err != nil {
		t.Fatalf("the draft was meant to pass the checks on its own: %v", err)
	}
	_, err := saveMerging(s, 1, draft, "")
	var stale *domain.StaleSettingsError
	if !errors.As(err, &stale) || stale.Newest != 2 || m.writes != 2 {
		t.Fatalf("got %v after %d writes, want a stale refusal naming v2 and nothing saved", err, m.writes)
	}
}

func TestAMergeThatLeavesTheNewestTextSavesNothing(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, file, 0, mergeBase)
	mustSave(t, s, file, 1, mergeTwice)
	got, err := saveMerging(s, 1, mergeTwice, "")
	if err != nil || !got.Unchanged || got.Version.N != 2 || m.writes != 2 {
		t.Fatalf("got %+v, %v after %d writes, want unchanged at v2", got, err, m.writes)
	}
}

func TestASaveThatDoesNotAskToMergeStaysStale(t *testing.T) {
	s, _ := fixture()
	mustSave(t, s, file, 0, mergeBase)
	mustSave(t, s, file, 1, mergeNoAPI)
	if _, err := save(s, file, 1, mergeTwice); !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("got %v, want a stale refusal", err)
	}
}
