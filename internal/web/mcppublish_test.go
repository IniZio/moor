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
type gatherNowhere struct{ Results }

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
type gatherOld struct{ Results }

func (gatherOld) Gather(context.Context, domain.TaskID, string, string) (domain.ResultManifest, error) {
	return domain.ResultManifest{}, fmt.Errorf("publish of 7: %w: %w", domain.ErrOldRunner, domain.ErrRefused)
}

// gatherNoStore is the results of a portal that has no blob store.
type gatherNoStore struct{ Results }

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
