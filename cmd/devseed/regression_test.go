package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// testBlobs is an in-process blob store that checks what is put in it, as S3 does.
func testBlobs(t *testing.T) domain.BlobStore {
	t.Helper()
	s, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// tasksOf is the tasks of the saved task spec in the schema at dsn at one of commits, oldest first.
func tasksOf(t *testing.T, dsn, spec string, commits []string) []domain.TaskID {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	rows, err := conn.Query(ctx, "SELECT id FROM tasks WHERE spec_name = $1 AND commit = ANY($2) ORDER BY id::bigint", spec, commits)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[domain.TaskID])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// Each seeded run of the Regression check publishes, through the task service, a report that includes its cases table:
// the report as one version, drawn with the table in place, and the table as the next; the Markdown regression check
// keeps one version, its tables written in the report.
func TestTheSeededRegressionCheckRunsPublishTheirReportAndItsTable(t *testing.T) {
	ctx := context.Background()
	dsn := pgtest.SchemaDSN(t)
	if err := run(ctx, dsn, testBlobs(t), time.Now().UTC(), 0); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	var commits []string
	for _, sc := range regressionScenes {
		commits = append(commits, sc.commit)
	}
	ids := tasksOf(t, dsn, "Regression check", commits)
	published := 0
	for _, id := range ids {
		if wantReportAndTable(t, db, id) {
			published++
		}
	}
	if published != len(regressionScenes) {
		t.Errorf("%d Regression check runs published, want %d", published, len(regressionScenes))
	}
	wantMarkdownCheck(t, db, tasksOf(t, dsn, "Markdown regression check", []string{""}))
}

// wantMarkdownCheck checks each of ids, the Markdown regression check's tasks, holds one version of its main output.
func wantMarkdownCheck(t *testing.T, db *store.Store, ids []domain.TaskID) {
	t.Helper()
	if len(ids) == 0 {
		t.Fatal("no task of the Markdown regression check")
	}
	for _, id := range ids {
		if vs, _ := db.Versions(context.Background(), id); len(vs) != 1 || vs[0].Output != domain.ResultOutput {
			t.Errorf("the markdown check's task %s versions %+v", id, vs)
		}
	}
}

// wantReportAndTable checks task id holds the report, drawn with its table in place, then the table, and says whether it
// published at all.
func wantReportAndTable(t *testing.T, db *store.Store, id domain.TaskID) bool {
	t.Helper()
	vs, err := db.Versions(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) == 0 {
		return false
	}
	if len(vs) != 2 || vs[0].Output != "report" || vs[1].Output != "cases" || vs[1].Manifest == nil || vs[1].Manifest.Entry != "cases.json" {
		t.Fatalf("task %s versions %+v, want the report then its table", id, vs)
	}
	if strings.Contains(vs[0].Summary, "![[cases]]") || !strings.Contains(vs[0].Summary, "| Case | Expected | Steps | Before shot |") || !strings.Contains(vs[0].Summary, "![](shots/") {
		t.Errorf("task %s keeps the report:\n%s", id, vs[0].Summary)
	}
	return true
}
