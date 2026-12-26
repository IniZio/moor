package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// gatherNowhere is the results of a replica that never gathers: the task's link is on another one.
// wordless is a Results whose tasks list no result words, so they take the defaults.
type wordless struct{ Results }

func (wordless) ResultWords(context.Context, domain.TaskID) (domain.ResultWords, error) {
	return nil, nil
}

func (wordless) PublishRules(context.Context, domain.TaskID) (string, error) {
	return domain.CaseTableRules(nil), nil
}

type gatherNowhere struct{ wordless }

func (gatherNowhere) Gather(context.Context, domain.TaskID, string, string) (domain.ResultManifest, error) {
	panic("gathered on a replica without the link")
}

// While the portal rolls out, the replica holding the task's link may be one release older, with no gather route: the
// desk reads that the portal is being updated and to publish again, not the older replica's 404.
func TestAPublishWhoseLinkIsOnAReplicaWithoutTheGatherRouteSaysToPublishAgain(t *testing.T) {
	older := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(older.Close)
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", RelinkWait: 50 * time.Millisecond}, Deps{
		Results: gatherNowhere{}, FileResults: true, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{holder: older.URL}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := callTool(t, timedServer(t, h), "publish", map[string]any{"path": "/share/page", "line": "Two files"})
	want := "the portal is being updated and the replica that reaches this task's desk cannot read its files yet. Call publish again in a minute.\n"
	if !isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
}

// gatherOld is the results of a replica whose task runs on a runner a release older than the publish tool.
type gatherOld struct{ wordless }

func (gatherOld) Gather(context.Context, domain.TaskID, string, string) (domain.ResultManifest, error) {
	return domain.ResultManifest{}, fmt.Errorf("publish of 7: %w: %w", domain.ErrOldRunner, domain.ErrRefused)
}

// gatherNoStore is the results of a portal that has no blob store.
type gatherNoStore struct{ wordless }

func (gatherNoStore) Gather(context.Context, domain.TaskID, string, string) (domain.ResultManifest, error) {
	return domain.ResultManifest{}, fmt.Errorf("publish /share/page: %w", domain.ErrNoBlobStore)
}

// A portal with no blob store cannot keep a folder, so the refusal ends with the command that still publishes a report
// or a page, and names both forms.
func TestOnAPortalWithNoBlobStoreThePublishToolEndsByNamingTheReportAndPageForms(t *testing.T) {
	text, isErr := callTool(t, publishPortal(t, gatherNoStore{}, true), "publish", map[string]any{"path": "/share/page", "line": "Two files"})
	const want = "publish <report.md | page.html> --verdict \"<one line, under 500 bytes, saying how it went>\" [--summary <file.md>] [--withdraw <version> --reason \"<why>\"]"
	if !isErr || !strings.Contains(text, "no blob store") || !strings.HasSuffix(strings.TrimSpace(text), want) {
		t.Errorf("error %v, %q, want it to end with %q", isErr, text, want)
	}
	if strings.Count(strings.TrimSpace(text), "\n") != 0 {
		t.Errorf("the refusal runs past one line: %q", text)
	}
}

func publishPortal(t *testing.T, results Results, files bool) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		Results: results, FileResults: files, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return timedServer(t, h)
}

// The desk is offered the publish tool only where its files can be kept: on a portal with a blob store.
func TestThePublishToolIsListedOnlyOnAPortalWithABlobStore(t *testing.T) {
	for files, want := range map[bool]bool{false: false, true: true} {
		cs, err := desk(t, publishPortal(t, gatherOld{}, files), "task.seven", nil)
		if err != nil {
			t.Fatal(err)
		}
		list, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		listed := slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "publish" })
		if listed != want {
			t.Errorf("blob store %v: publish listed %v, want %v", files, listed, want)
		}
	}
}

// A runner a release older cannot read the desk's files, so the refusal gives the whole command that still publishes.
func TestOnARunnerTooOldThePublishToolGivesTheWholeCommandToRunInstead(t *testing.T) {
	text, isErr := callTool(t, publishPortal(t, gatherOld{}, true), "publish", map[string]any{"path": "/share/page", "line": "Two files"})
	want := "publish <report.md | page.html> --verdict \"<one line, under 500 bytes, saying how it went>\" [--summary <file.md>] [--withdraw <version> --reason \"<why>\"]"
	if !isErr || !strings.Contains(text, want) {
		t.Errorf("error %v, %q, want it to give %q", isErr, text, want)
	}
}

// regressionWords is a Results whose task lists the Regression check's words.
type regressionWords struct{ gatherOld }

func (regressionWords) ResultWords(context.Context, domain.TaskID) (domain.ResultWords, error) {
	return domain.ResultWords{
		{Word: "Pass", Outcome: domain.OutcomePass},
		{Word: "Regression", Outcome: domain.OutcomeFail},
		{Word: "Already failing", Outcome: domain.OutcomeSkip},
		{Word: "Needs data", Outcome: domain.OutcomeBlocked},
	}, nil
}

func (r regressionWords) PublishRules(ctx context.Context, id domain.TaskID) (string, error) {
	words, err := r.ResultWords(ctx, id)
	return domain.CaseTableRules(words), err
}

// declaredOutputs is a Results whose task declares a report page and a cases table, the rules of which its Declared gives.
type declaredOutputs struct {
	gatherOld
	d domain.Declared
}

func (r declaredOutputs) PublishRules(context.Context, domain.TaskID) (string, error) {
	return r.d.Rules(), nil
}

// The agent reads its own task's result words where it learns how to publish, and which of them needs a section.
func TestThePublishToolTellsTheAgentItsTasksResultWords(t *testing.T) {
	cs, err := desk(t, publishPortal(t, regressionWords{}, true), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "publish" })
	if i < 0 {
		t.Fatal("no publish tool")
	}
	for _, want := range []string{"one of this task's result words: Pass, Regression, Already failing, Needs data.", "A case whose result is Needs data needs a section headed exactly by its id"} {
		if !strings.Contains(list.Tools[i].Description, want) {
			t.Errorf("the description %q does not say %q", list.Tools[i].Description, want)
		}
	}
}

// publishDescription is the description of the publish tool the desk of task seven is offered.
func publishDescription(t *testing.T, results Results) string {
	t.Helper()
	cs, err := desk(t, publishPortal(t, results, true), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "publish" })
	if i < 0 {
		t.Fatal("no publish tool")
	}
	return list.Tools[i].Description
}

// casesDeclared is the outputs block a saved task writes for a report page and a cases table that its check follows.
func casesDeclared(t *testing.T) domain.Declared {
	t.Helper()
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "case", Type: domain.ColumnText, Unique: true},
			{Name: "evidence", Type: domain.ColumnFiles, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Pass"}},
			{Name: "result", Type: domain.ColumnChoice, Of: domain.ResultWords{
				{Word: "Pass", Outcome: domain.OutcomePass},
				{Word: "Looks off", Outcome: domain.OutcomeLook},
				{Word: "Fail", Outcome: domain.OutcomeFail},
				{Word: "Blocked", Outcome: domain.OutcomeBlocked},
			}},
			{Name: "reason", Type: domain.ColumnText, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Blocked"}},
		}},
	}, "cases.result")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return d
}

// A task that declares its outputs is told them where it learns how to publish: each name, its type, its columns and
// their rules, and which to publish first. It is not told the case tables of a report, which no output of it holds.
func TestThePublishToolShowsTheOutputsTheTaskDeclares(t *testing.T) {
	desc := publishDescription(t, declaredOutputs{d: casesDeclared(t)})
	for _, want := range []string{
		"report (page)", "cases (table)", "case (text, unique)", "evidence (", "required when result is Pass",
		"result (one of Pass, Looks off, Fail, Blocked)", "reason (text, required when result is Blocked)", "Publish report first",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description does not say %q:\n%s", want, desc)
		}
	}
	for _, never := range []string{"case tables", "Case, the case's stable id"} {
		if strings.Contains(desc, never) {
			t.Errorf("the description of a task that declares its outputs still says %q:\n%s", never, desc)
		}
	}
	if loc := commentWords.FindStringIndex(desc); loc != nil {
		t.Errorf("the description says %q, a word an agent reads nothing of in what it publishes", desc[loc[0]:loc[1]])
	}
}

// A task that declares nothing is told what it was: the case tables of a report, in its own result words.
func TestThePublishToolOfATaskThatDeclaresNothingEndsWithTheCaseTableRules(t *testing.T) {
	desc := publishDescription(t, regressionWords{})
	want, _ := regressionWords{}.PublishRules(context.Background(), "7")
	if !strings.HasSuffix(desc, want) || !strings.Contains(want, "one of this task's result words: Pass, Regression") {
		t.Errorf("the description %q does not end with %q", desc, want)
	}
	if strings.Contains(desc, "This task declares its outputs") {
		t.Errorf("a task that declares nothing is told its outputs: %q", desc)
	}
}

// A task that waits for the tasks it started holds no slot, so its publish gets the refusal its other tools get, before
// any file is read from its desk.
func TestAPublishWhileTheTaskWaitsForTheTasksItStartedIsRefusedBeforeAnyUpload(t *testing.T) {
	waiting := domain.Task{ID: "7", State: domain.Waiting, Awaits: domain.AwaitsStarted}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		Results: gatherNowhere{}, FileResults: true, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: waiting},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := callTool(t, timedServer(t, h), "publish", map[string]any{"path": "/share/page", "line": "Two files"})
	if !isErr || text != startsWaitRefusal {
		t.Errorf("error %v, %q, want %q", isErr, text, startsWaitRefusal)
	}
}
