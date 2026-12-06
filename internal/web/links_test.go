package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// linkTasks serves one task and its rows, as a store would.
type linkTasks struct {
	TaskReader
	t    domain.Task
	rows []domain.EventRow
}

func (l linkTasks) Load(context.Context, domain.TaskID) (domain.Task, error) { return l.t, nil }

func (l linkTasks) EventsAfter(_ context.Context, _ domain.TaskID, after int64, _ int) ([]domain.EventRow, error) {
	if after > 0 {
		return nil, nil
	}
	return l.rows, nil
}

func (linkTasks) HasNewer(context.Context, domain.Task) (bool, error) { return false, nil }

func (linkTasks) TaskStamp(context.Context, domain.Sight) (string, error) { return "1", nil }

func (linkTasks) Starters(context.Context, domain.TaskFilter) ([]string, error) { return nil, nil }

func (linkTasks) NewestNote(context.Context, domain.TaskID, string) (domain.EventRow, bool, error) {
	return domain.EventRow{}, false, nil
}

func (linkTasks) TaskRepositories(context.Context, domain.TaskFilter) ([]domain.Repo, error) {
	return nil, nil
}

func (linkTasks) ListTasks(context.Context, domain.TaskFilter) (domain.TaskList, error) {
	return domain.TaskList{}, nil
}

// forgeEvents reads events the way a forge's adapter does, with the addresses it makes.
type forgeEvents struct{}

func (forgeEvents) ReadEvent(domain.Event) (domain.EventText, bool) {
	return domain.EventText{Title: "Add coupons", Subject: "pull request #90", URL: "https://forge.example/example-org/shop-web/pull/90"}, true
}

func (forgeEvents) AnswerURL(_ domain.Event, d domain.DeliveredData) (string, bool) {
	return "https://forge.example/example-org/shop-web/pull/90#note-" + d.ExternalID, true
}

// plainEvents reads events of a source that cannot link its answers.
type plainEvents struct{}

func (plainEvents) ReadEvent(domain.Event) (domain.EventText, bool) {
	return domain.EventText{Subject: "pull request #90"}, true
}

type forgeHome struct{}

func (forgeHome) FileURL(file string, commit domain.Commit) (string, bool) {
	return "https://forge.example/example-org/team-home/blob/" + string(commit) + "/" + file, true
}

type homeSpecs struct{ files []domain.SpecFile }

func (h homeSpecs) TaskSpecs(context.Context) ([]domain.SpecFile, error) { return h.files, nil }

type linkSettings struct {
	SettingsService
	entries []domain.SettingsEntry
}

func (l linkSettings) Current(context.Context) (domain.SettingsVersion, error) {
	return l.entries[0].SettingsVersion, nil
}

func (l linkSettings) History(context.Context) ([]domain.SettingsEntry, error) { return l.entries, nil }

func (linkSettings) Allowed(context.Context) ([]domain.Repo, error) { return nil, nil }

func (linkSettings) Secrets(context.Context) ([]domain.SecretChip, error) { return nil, nil }

// noMachines knows no machine, so a task's runner reads as unknown and the page says nothing about it.
type noMachines struct{ MachineService }

func (noMachines) Machine(context.Context, domain.RunnerID) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}

func pageAt(t *testing.T, deps Deps, path string) (int, string) {
	t.Helper()
	deps.Machines = noMachines{}
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-User", "Mia")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// answered is the reviewed task of the Run page tests, with the home commit its spec was read at.
func answered() (domain.Task, []domain.EventRow) {
	task, rows := reviewed()
	task.HomeCommit, task.LastSeq = "9a8b7c6d5e4f", rows[len(rows)-1].Seq
	return task, rows
}

func hasAll(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("page lacks %s", w)
		}
	}
}

func TestTheAnswerLinksToThePostedCommentAndNamesThePullRequest(t *testing.T) {
	task, rows := answered()
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}}
	comment := `href="https://forge.example/example-org/shop-web/pull/90#note-c-77"`
	for _, path := range []string{"/tasks/142", "/tasks/142/answer"} {
		code, body := pageAt(t, deps, path)
		if code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
		hasAll(t, body, comment, "pull request #90")
	}
}

func TestAnAnswerOfASourceThatCannotLinkItStaysPlainText(t *testing.T) {
	task, rows := answered()
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": plainEvents{}}}
	code, body := pageAt(t, deps, "/tasks/142")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body, "Commented on pull request #90")
	if strings.Contains(body, "#note-") || strings.Contains(body, "issuecomment") {
		t.Error("page links a comment its source gave no address for")
	}
}

func TestTheRunPageLinksTheSpecFileAtTheHomeCommitTheTaskUsed(t *testing.T) {
	task, rows := answered()
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}, Home: forgeHome{}}
	_, body := pageAt(t, deps, "/tasks/142")
	hasAll(t, body, `href="https://forge.example/example-org/team-home/blob/9a8b7c6d5e4f/tasks/pr-evidence.yaml"`)

	task.HomeCommit = ""
	deps.Tasks = linkTasks{t: task, rows: rows}
	_, body = pageAt(t, deps, "/tasks/142")
	if strings.Contains(body, "team-home") {
		t.Error("a task with no home commit links its spec file anyway")
	}
	hasAll(t, body, "Task spec file")
}

func TestTheRunPageLinksTheSavedTaskOfATaskThatStartedFromASavedVersion(t *testing.T) {
	task, rows := answered()
	task.SpecVersion = 2
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}, Home: forgeHome{}}
	_, body := pageAt(t, deps, "/tasks/142")
	hasAll(t, body, `href="/task-specs/pr-evidence"`, "Task spec file")
	if strings.Contains(body, "team-home/blob/") {
		t.Error("a task that started from a saved version links the home's file")
	}
}

func TestTheSpecHeadingLinksTheFileAtTheCommitItWasRead(t *testing.T) {
	spec := domain.SpecFile{File: "tasks/pr-evidence.yaml", Commit: "c0ffee1234", Spec: domain.TaskSpec{Name: "PR evidence", Prompt: "p"}}
	deps := Deps{Tasks: linkTasks{}, Settings: linkSettings{}, Specs: homeSpecs{[]domain.SpecFile{spec}}, Home: forgeHome{}}
	code, body := pageAt(t, deps, "/tasks?spec=PR+evidence")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body, `href="https://forge.example/example-org/team-home/blob/c0ffee1234/tasks/pr-evidence.yaml"`)
}

func TestSettingsUsedOpensSettingsWithHistoryAtThatVersion(t *testing.T) {
	task, rows := answered()
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}}
	_, body := pageAt(t, deps, "/tasks/142")
	hasAll(t, body, `href="/settings?version=4"`)

	rows = (&script{id: "9"}).state(0, 0, domain.Queued, "started").rows
	bare := taskIn("9", domain.Running)
	bare.LastSeq = rows[len(rows)-1].Seq
	deps.Tasks = linkTasks{t: bare, rows: rows}
	_, body = pageAt(t, deps, "/tasks/9")
	hasAll(t, body, `href="/settings"`)
	if strings.Contains(body, "version=") {
		t.Error("a task that applied no settings version points at one")
	}
}

func TestSettingsWithAVersionShowsHistoryOpenedOnThatVersion(t *testing.T) {
	entry := func(n int, text string) domain.SettingsEntry {
		return domain.SettingsEntry{
			SettingsVersion: domain.SettingsVersion{N: n, Text: text, SavedBy: "Mia"},
			Diff:            []domain.DiffLine{{Kind: domain.DiffAdded, Text: text}},
		}
	}
	deps := Deps{Settings: linkSettings{entries: []domain.SettingsEntry{entry(5, "five"), entry(4, "four-marker"), entry(3, "three")}}}
	code, body := pageAt(t, deps, "/settings?version=4")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body, `aria-label="Changes in v4"`, "four-marker", `aria-pressed="true"`)
	if strings.Contains(body, `aria-label="Changes in v5"`) {
		t.Error("the diff of another version is open")
	}
	_, plain := pageAt(t, deps, "/settings")
	if strings.Contains(plain, "Changes in v") {
		t.Error("plain Settings opens a diff")
	}
	code, _ = pageAt(t, deps, "/settings?version=99")
	if code != http.StatusOK {
		t.Errorf("an unknown version should still open Settings, got %d", code)
	}
}
