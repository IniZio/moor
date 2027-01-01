package task_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// declWords are the words of the cases table's result column.
var declWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Fail", Outcome: domain.OutcomeFail},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// declSpec is the outputs block of the section 3 spec: a report page and a cases table, whose result column is the check.
func declSpec(t *testing.T) domain.Declared {
	t.Helper()
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "case", Type: domain.ColumnText, Unique: true},
			{Name: "evidence", Type: domain.ColumnFiles, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Pass"}},
			{Name: "result", Type: domain.ColumnChoice, Of: declWords},
			{Name: "reason", Type: domain.ColumnText, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Blocked"}},
		}},
	}, "cases.result")
	if len(errs) > 0 {
		t.Fatalf("the declaration is good: %v", errs)
	}
	return d
}

// readableBlobs is heldBlobs that also gives back what it holds.
type readableBlobs struct{ *heldBlobs }

func (b readableBlobs) Get(_ context.Context, key string, _ domain.BlobRange) (io.ReadCloser, error) {
	data, ok := b.blobs[key]
	if !ok {
		return nil, domain.ErrBlobAbsent
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// declHarness is a running task whose saved task declares the section 3 outputs, with a blob store.
func declHarness(t *testing.T) (*harness, readableBlobs, domain.TaskID) {
	t.Helper()
	blobs := readableBlobs{&heldBlobs{blobs: map[string][]byte{}}}
	h := withBlobs(t, blobs)
	return h, blobs, h.reach(domain.Plain, domain.Running)
}

func declPage(digest, name string, d domain.Declared) task.PublishInput {
	return task.PublishInput{Output: name, Line: "pass: all good", EntryURL: "u", Digest: digest, Page: []byte("<p>report</p>"), Declared: d}
}

// declFiles publishes entry with the other files beside it, to the output name.
func (b readableBlobs) declFiles(id domain.TaskID, d domain.Declared, digest, name, entry string, files map[string]string) task.PublishInput {
	m := b.put(id, files)
	m.Entry = entry
	in := manifestInput(digest, m)
	in.Output, in.Declared = name, d
	return in
}

const goodCases = `[
 {"case":"login","evidence":["shots/a.png"],"result":"Pass"},
 {"case":"logout","evidence":["shots/b.png"],"result":"Pass"},
 {"case":"export","result":"Fail"}
]`

var goodFiles = map[string]string{"cases.json": goodCases, "shots/a.png": "a", "shots/b.png": "b"}

func TestDeclaredPublishRefusesWhatTheTaskDoesNotDeclare(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	tests := []struct {
		name string
		in   task.PublishInput
		want string
	}{
		{"a name it does not declare", declPage("d0", "notes", d), "declares the outputs report, cases"},
		{"a side output before the main one", blobs.declFiles(id, d, "d2", "cases", "cases.json", goodFiles), "publish report first"},
	}
	refuse := func(in task.PublishInput, want string) {
		t.Helper()
		_, err := h.svc.Publish(h.ctx(), id, in)
		if !errors.Is(err, task.ErrBadInput) || !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want a bad input that says %q", err, want)
		}
	}
	for _, tc := range tests {
		refuse(tc.in, tc.want)
	}
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 0 {
		t.Errorf("a refused publish left versions: %+v", vs)
	}
	h.ok(h.svc.Publish(h.ctx(), id, declPage("d1", "report", d)))
	refuse(blobs.declFiles(id, d, "d3", "cases", "cases.png", map[string]string{"cases.png": "png"}), "cases is a table")
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 1 {
		t.Errorf("a refused publish left versions: %+v", vs)
	}
}

func TestDeclaredPublishKeepsADrawnTableAndCountsItsCheckColumn(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	h.ok(h.svc.Publish(h.ctx(), id, declPage("d1", "", d)))
	h.turnEnded(id, 1)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.declFiles(id, d, "d2", "CASES", "cases.json", goodFiles)))
	vs, _ := h.mem.Versions(h.ctx(), id)
	if len(vs) != 2 || vs[0].Output != "report" || vs[1].Output != "cases" {
		t.Fatalf("versions = %+v", vs)
	}
	for _, want := range []string{"| case | evidence | result | reason |", "login", "export", "Fail"} {
		if !strings.Contains(vs[1].Summary, want) {
			t.Errorf("the kept summary lacks %q:\n%s", want, vs[1].Summary)
		}
	}
	row := publishedRow(t, h.mem.Events(id), 2)
	if row.Counts != "1 Fail · 2 Pass" || row.Output != "cases" || !row.Report {
		t.Errorf("row = %+v", row)
	}
	if h.get(id).State != domain.Delivering && h.get(id).State != domain.Done {
		t.Errorf("a side output moved the task to %s", h.get(id).State)
	}
}

func TestDeclaredPublishRefusesRowsThatBreakAColumnRule(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	h.ok(h.svc.Publish(h.ctx(), id, declPage("d1", "", d)))
	bad := map[string]string{"cases.json": `[{"case":"login","result":"Pass"}]`}
	_, err := h.svc.Publish(h.ctx(), id, blobs.declFiles(id, d, "d2", "cases", "cases.json", bad))
	if !errors.Is(err, task.ErrBadInput) || !errors.Is(err, domain.ErrBadOutput) ||
		!strings.Contains(err.Error(), "row 1 has no evidence, which is required when result is Pass") {
		t.Fatalf("err = %v", err)
	}
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 1 {
		t.Errorf("the refused rows left a version: %+v", vs)
	}
}

func TestDeclaredPublishDoesNotReadAMarkdownCaseTable(t *testing.T) {
	h, _, id := declHarness(t)
	d := declSpec(t)
	in := declPage("d1", "", d)
	in.Page, in.Report = nil, true
	in.Summary = "| Case | Result |\n| --- | --- |\n| login | Maybe |\n| login | Pass |"
	h.ok(h.svc.Publish(h.ctx(), id, in))
	if row := publishedRow(t, h.mem.Events(id), 1); row.Counts != "" || row.Output != "report" {
		t.Errorf("row = %+v", row)
	}
}

func TestATaskThatDeclaresNothingKeepsTodaysCaseTables(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	in := task.PublishInput{
		Line: "l", EntryURL: "u", Digest: "d1", Page: []byte("p"), Report: true,
		Summary: "| Case | Result |\n| --- | --- |\n| login | Pass |\n| export | Fail |",
	}
	h.ok(h.svc.Publish(h.ctx(), id, in))
	if row := publishedRow(t, h.mem.Events(id), 1); row.Counts != "1 Fail · 1 Pass" || row.Output != "result" {
		t.Errorf("row = %+v", row)
	}
	bad := in
	bad.Digest, bad.Summary = "d2", "| Case | Result |\n| --- | --- |\n| login | Maybe |"
	if _, err := h.svc.Publish(h.ctx(), id, bad); !errors.Is(err, task.ErrBadInput) {
		t.Errorf("a result word the task does not use was taken: %v", err)
	}
}

// A published row records how the task's cases stand once its version is in: a report published after the check
// table keeps the table's counts.
func TestAReportRepublishedAfterTheCheckTableKeepsTheTablesCounts(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	h.ok(h.svc.Publish(h.ctx(), id, declPage("d1", "", d)))
	h.ok(h.svc.Publish(h.ctx(), id, blobs.declFiles(id, d, "d2", "cases", "cases.json", goodFiles)))
	again := declPage("d3", "report", d)
	again.Page = []byte("<p>report again</p>")
	h.ok(h.svc.Publish(h.ctx(), id, again))
	if row := publishedRow(t, h.mem.Events(id), 3); row.Output != "report" || row.Counts != "1 Fail · 2 Pass" || row.Worst != domain.OutcomeFail {
		t.Errorf("row = %+v", row)
	}
}

func TestASideOutputOfATaskThatDeclaresNothingKeepsTheCountsOfItsReport(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{
		Line: "l", EntryURL: "u", Digest: "d1", Page: []byte("p"), Report: true,
		Summary: "| Case | Result |\n| --- | --- |\n| login | Pass |\n| export | Fail |",
	}))
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Output: "notes", Line: "notes", EntryURL: "u", Digest: "d2", Page: []byte("n")}))
	if row := publishedRow(t, h.mem.Events(id), 2); row.Output != "notes" || row.Counts != "1 Fail · 1 Pass" || row.Worst != domain.OutcomeFail {
		t.Errorf("row = %+v", row)
	}
}
