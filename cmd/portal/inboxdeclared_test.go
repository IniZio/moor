package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// checksSpec is a task's own spec that declares a report and a cases table, and takes its check from the table.
const checksSpec = `name: "Checks"
on:
  workflow_dispatch:
prompt: Check the shop
outputs:
  report:
    type: page
  cases:
    type: table
    columns:
      case: {type: text, unique: true}
      result:
        type: choice
        of: {Pass: pass, Looks off: look, Fail: fail, Blocked: blocked}
      reason:
        type: text
        required_when: {result: Blocked}
check:
  from: cases.result
`

const checksCases = `[
 {"case":"login","result":"Pass"},
 {"case":"export","result":"Fail"},
 {"case":"deploy","result":"Blocked","reason":"waiting for the staging key"},
 {"case":"billing","result":"Looks off"}
]`

// inboxFilesRig is an inbox app with a blob store, so a task can publish a table.
func inboxFilesRig(t *testing.T) filesRig {
	t.Helper()
	store, err := blobs.New(blobstest.Start(t))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t, func(c *config) {
		c.blobStore, c.publicURL, c.notifyEvery = store, "https://portal.example.test", time.Hour
	}).withRepos()
	return filesRig{app: a, blobs: store}
}

// runningUnder is a running task of Mia's whose own spec is text, at the version after the one it started with.
func runningUnder(t *testing.T, r filesRig, text string) string {
	t.Helper()
	ctx := context.Background()
	id := runningPlain(t, r.app, "")
	_, db := r.tasks()
	tk, err := db.Load(ctx, domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.OwnSpecFile(tk.ID), Base: tk.SpecVersion, Text: text, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	tk.SpecVersion++
	if _, err := db.Save(ctx, domain.TaskWrite{Task: tk}); err != nil {
		t.Fatal(err)
	}
	return id
}

// publishReport publishes a markdown report as the output name through the publish route, under the key.
func publishReport(t *testing.T, r filesRig, id, name, key, report string) {
	t.Helper()
	call := map[string]any{"line": "done", "page": report, "key": key, "markdown": true}
	if name != "" {
		call["name"] = name
	}
	r.do(folderReq(id, r.taskToken(id), call)).has(t, http.StatusOK)
}

// publishCases publishes the cases table as the answer service does: with the outputs and words the task's spec gives.
func publishCases(t *testing.T, r filesRig, id string) {
	t.Helper()
	ctx := context.Background()
	_, db := r.tasks()
	tk, err := db.Load(ctx, domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := taskSpecOf(db)(ctx, tk)
	if err != nil {
		t.Fatal(err)
	}
	r.publishWith(id, []file{{"cases.json", "application/json", checksCases}}, func(in *task.PublishInput) {
		in.Output, in.Words, in.Declared = "cases", spec.Words(), spec.Outputs
	})
}

// endChecks ends task id a minute ago, as its harness would.
func endChecks(t *testing.T, r filesRig, id string) {
	t.Helper()
	ctx := context.Background()
	_, db := r.tasks()
	tk, err := db.Load(ctx, domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	tk.State, tk.EndedAt = domain.Done, time.Now().Add(-time.Minute)
	if _, err := db.Save(ctx, domain.TaskWrite{Task: tk}); err != nil {
		t.Fatal(err)
	}
}

// checkInboxRaised checks the inbox row of the ended task counts its look and blocked cases and its detail lists them,
// the blocked one with its reason and a link to its section, and no failed or passing case.
func checkInboxRaised(t *testing.T, r filesRig, id string) {
	t.Helper()
	list := inboxOf(r.app, "Mia")
	list.has(t, http.StatusOK, "1 Looks off · 1 Blocked")
	detail := inboxDetails(r.app, "Mia")
	detail.has(t, http.StatusOK, "deploy", "waiting for the staging key", "billing", "Looks off", "Blocked", `href="/results/`+id+`/`)
	for _, gone := range []string{"export", "login"} {
		if strings.Contains(detail.body, gone) {
			t.Errorf("the detail lists %s, which no person must look at: %s", gone, detail.body)
		}
	}
}

func TestTheInboxCountsAndListsTheRaisedCasesOfADeclaredCheckTable(t *testing.T) {
	t.Parallel()
	r := inboxFilesRig(t)
	id := runningUnder(t, r, checksSpec)
	publishReport(t, r, id, "report", "k1", "# Checks\n\nOne case failed and one is blocked.\n")
	publishCases(t, r, id)
	endChecks(t, r, id)
	checkInboxRaised(t, r, id)
}

func TestTheInboxKeepsTheCountsOfADeclaredCheckTableWhenTheReportIsRepublished(t *testing.T) {
	t.Parallel()
	r := inboxFilesRig(t)
	id := runningUnder(t, r, checksSpec)
	publishReport(t, r, id, "report", "k1", "# Checks\n\nOne case failed and one is blocked.\n")
	publishCases(t, r, id)
	publishReport(t, r, id, "report", "k2", "# Checks\n\nOne case failed, one is blocked, and one looks off.\n")
	endChecks(t, r, id)
	checkInboxRaised(t, r, id)
}

func TestASideOutputOfATaskThatDeclaresNothingKeepsTheInboxCountsOfItsReport(t *testing.T) {
	t.Parallel()
	r := inboxFilesRig(t)
	id := runningPlain(t, r.app, "")
	publishReport(t, r, id, "", "k1", raisedReport)
	publishReport(t, r, id, "notes", "k2", "# Notes\n\nNothing to add.\n")
	endChecks(t, r, id)
	inboxOf(r.app, "Mia").has(t, http.StatusOK, "2 Looks off · 1 Blocked")
}
