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
	// outs are the outputs the listing of t carries.
	outs []domain.Output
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

func (linkTasks) TaskCounts(context.Context, domain.Sight) ([]domain.RepoTaskCount, error) {
	return nil, nil
}

func (l linkTasks) ListTasks(context.Context, domain.TaskFilter) (domain.TaskList, error) {
	if len(l.outs) == 0 {
		return domain.TaskList{}, nil
	}
	return domain.TaskList{Items: []domain.TaskListing{{Task: l.t, Outputs: l.outs}}}, nil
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

func (linkSettings) Newest(context.Context) (domain.Settings, error) { return domain.Settings{}, nil }

func (linkSettings) Allowed(context.Context) ([]domain.Repo, error) { return nil, nil }

func (linkSettings) YourKeys(context.Context, domain.Person) ([]domain.OwnKey, error) {
	return nil, nil
}

func (linkSettings) Secrets(context.Context) ([]domain.SecretChip, error) { return nil, nil }

// noMachines knows no machine, so a task's runner reads as unknown and the page says nothing about it.
type noMachines struct{ MachineService }

func (noMachines) Machine(context.Context, domain.RunnerID) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}

func (noMachines) Machines(context.Context) ([]domain.Machine, error) { return nil, nil }

func (noMachines) Queue(context.Context) ([]domain.QueuedTask, error) { return nil, nil }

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
	hasAll(t, body, "Comment on pull request #90", "posted ")
	if strings.Contains(body, "#note-") || strings.Contains(body, "issuecomment") {
		t.Error("page links a comment its source gave no address for")
	}
}

func TestTheRunPageLinksTheSpecFileAtTheHomeCommitTheTaskUsed(t *testing.T) {
	task, rows := answered()
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}, Home: forgeHome{}}
	_, body := pageAt(t, deps, "/tasks/142/activity")
	hasAll(t, body, `href="https://forge.example/example-org/team-home/blob/9a8b7c6d5e4f/tasks/pr-evidence.yaml"`)

	task.HomeCommit = ""
	deps.Tasks = linkTasks{t: task, rows: rows}
	_, body = pageAt(t, deps, "/tasks/142/activity")
	if strings.Contains(body, "team-home") {
		t.Error("a task with no home commit links its spec file anyway")
	}
	hasAll(t, body, "Saved task at start")
}

func TestTheRunPageLinksTheSavedTaskOfATaskThatStartedFromASavedVersion(t *testing.T) {
	task, rows := answered()
	task.SpecVersion = 2
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}, Home: forgeHome{}}
	_, body := pageAt(t, deps, "/tasks/142/activity")
	hasAll(t, body, `href="/task-specs/pr-evidence"`, "Saved task at start")
	if strings.Contains(body, "team-home/blob/") {
		t.Error("a task that started from a saved version links the home's file")
	}
}

func TestSettingsUsedOpensSettingsWithHistoryAtThatVersion(t *testing.T) {
	task, rows := answered()
	deps := Deps{Tasks: linkTasks{t: task, rows: rows}, Events: domain.EventReaders{"github": forgeEvents{}}}
	_, body := pageAt(t, deps, "/tasks/142/activity")
	hasAll(t, body, `href="/settings/history?version=4"`)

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
	code, body := pageAt(t, deps, "/settings/history?version=4")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	hasAll(t, body, `id="diff-4" data-detail><td colspan="5">`, "four-marker", `id="diff-5" data-detail hidden`)
	_, plain := pageAt(t, deps, "/settings/history")
	hasAll(t, plain, `id="diff-5" data-detail><td colspan="5">`, `id="diff-4" data-detail hidden`)
	code, _ = pageAt(t, deps, "/settings/history?version=99")
	if code != http.StatusOK {
		t.Errorf("an unknown version should still open History, got %d", code)
	}
}
