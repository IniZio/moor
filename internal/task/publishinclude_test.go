package task_test

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// includingReport is the folder of a report whose index.md includes the cases table, with the table and its shots.
func includingReport(report, cases string) map[string]string {
	return map[string]string{"index.md": report, "cases.json": cases, "shots/a.png": "a", "shots/b.png": "b"}
}

const includeDoc = "# Regression check\n\nThe login and the export were tested.\n\n![[cases]]\n"

// publishReport publishes the folder as the report, its index.md the page, as the publish tool hands over a markdown
// report.
func (b readableBlobs) publishReport(id domain.TaskID, d domain.Declared, digest string, files map[string]string, ws ...domain.Withdrawal) task.PublishInput {
	in := b.declFiles(id, d, digest, "", "index.md", files)
	in.Line, in.Summary, in.Report, in.Withdraw = "fail: the export broke", files["index.md"], true, ws
	return in
}

func TestPublishingTheReportMakesItsIncludedTableTheNextVersion(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	out := h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", includingReport(includeDoc, goodCases))))
	vs, _ := h.mem.Versions(h.ctx(), id)
	if len(vs) != 2 || vs[0].Output != "report" || vs[1].Output != "cases" {
		t.Fatalf("versions = %+v, want the report then its table", vs)
	}
	wantReportAndTable(t, vs[0], vs[1])
	h.turnEnded(id, 1)
	row := publishedRow(t, h.mem.Events(id), 2)
	if row.Output != "cases" || row.Rev != 1 || !row.Report || row.Counts != "1 Fail · 2 Pass" || row.Line != threeCounts || (row.File == nil || row.File.Path != "cases.json") {
		t.Errorf("the table's row = %+v", row)
	}
	if row := publishedRow(t, h.mem.Events(id), 1); row.Output != "report" || row.Counts != "1 Fail · 2 Pass" || row.Worst != domain.OutcomeFail {
		t.Errorf("the report's row = %+v, want the counts of the table it includes", row)
	}
	if st := h.get(id).State; st != domain.Done || len(out.Effects) != 0 {
		t.Errorf("state %s, effects %+v: the report moves the task as the main output does", st, out.Effects)
	}
}

const threeCounts = "3 cases · 2 Pass · 1 Fail"

// wantReportAndTable checks the report keeps its line and the text a person reads, the table drawn in place, and the
// table's version keeps the table under its counts line, opening on its own entry.
func wantReportAndTable(t *testing.T, report, cases domain.ResultVersion) {
	t.Helper()
	for _, want := range []string{"The login and the export were tested.", threeCounts, "| case | evidence | result | reason |", "| login | ![](shots/a.png) | Pass |  |"} {
		if !strings.Contains(report.Summary, want) {
			t.Errorf("the report's kept text lacks %q:\n%s", want, report.Summary)
		}
	}
	if strings.Contains(report.Summary, "![[cases]]") || report.Line != "fail: the export broke" {
		t.Errorf("the report keeps the line %q and the text:\n%s", report.Line, report.Summary)
	}
	if cases.Line != threeCounts || !strings.HasPrefix(cases.Summary, "| case | evidence | result | reason |") || cases.Manifest == nil || cases.Manifest.Entry != "cases.json" {
		t.Errorf("the table's version = %+v", cases)
	}
	if cases.EntryURL != "https://pages.example/2" {
		t.Errorf("the table's page is %q", cases.EntryURL)
	}
}

func TestAReportThatIncludesNoTablePublishesAsToday(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	doc := "# Report\n\nAll was checked. The line ![[cases]] in a sentence stays.\n"
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", includingReport(doc, goodCases))))
	vs, _ := h.mem.Versions(h.ctx(), id)
	want, _ := domain.CleanReport(doc)
	if len(vs) != 1 || vs[0].Summary != want {
		t.Errorf("versions = %+v, want the report alone with its text cleaned", vs)
	}
}

func TestAnIncludedTableThatDoesNotFitRefusesTheWholePublish(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	alone := "row 1 has no evidence, which is required when result is Pass"
	noTable := "the line ![[cases]] includes the table cases, but the folder holds neither cases.json nor cases.csv"
	missing := includingReport(includeDoc, "")
	delete(missing, "cases.json")
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"a row that breaks a rule": {includingReport(includeDoc, `[{"case":"login","result":"Pass"}]`), alone},
		"no table in the folder":   {missing, noTable},
	} {
		_, err := h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d-"+name, c.files))
		if !errors.Is(err, task.ErrBadInput) || !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want a bad input that says %q", name, err, c.want)
		}
	}
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 0 || h.get(id).State != domain.Running {
		t.Errorf("a refused publish left versions %+v and the task %s", vs, h.get(id).State)
	}
}

func TestRepublishingTheReportMakesATableVersionOnlyWhenTheTableChanged(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	first := includingReport(includeDoc, goodCases)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", first)))
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", first)))
	reworded := includingReport("# Regression check\n\nReworded.\n\n![[cases]]\n", goodCases)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d2", reworded)))
	if vs, _ := h.mem.Versions(h.ctx(), id); outputsOf(vs) != "report cases report" {
		t.Fatalf("versions = %s, want no second table for the same table", outputsOf(vs))
	}
	newShot := maps.Clone(reworded)
	newShot["shots/a.png"] = "a, taken again"
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d3", newShot)))
	fixed := includingReport(includeDoc, strings.Replace(goodCases, `"result":"Fail"`, `"result":"Pass","evidence":["shots/b.png"]`, 1))
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d4", fixed)))
	vs, _ := h.mem.Versions(h.ctx(), id)
	if outputsOf(vs) != "report cases report report cases report cases" {
		t.Fatalf("versions = %s, want a table version for a new shot and for new rows", outputsOf(vs))
	}
	if row := publishedRow(t, h.mem.Events(id), 7); row.Rev != 3 || row.Counts != "3 Pass" {
		t.Errorf("the newest table's row = %+v", row)
	}
}

func outputsOf(vs []domain.ResultVersion) string {
	names := make([]string, len(vs))
	for i, v := range vs {
		names[i] = v.Output
	}
	return strings.Join(names, " ")
}

func TestAReportThatIncludesATableWithdrawsOnlyItsOwnVersions(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", includingReport(includeDoc, goodCases))))
	again := includingReport("# Regression check\n\nAgain.\n\n![[cases]]\n", goodCases)
	_, err := h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d2", again, domain.Withdrawal{Version: 2, Reason: "wrong rows"}))
	if !errors.Is(err, task.ErrBadInput) || !strings.Contains(err.Error(), "only a new version of that one withdraws it") {
		t.Fatalf("withdrawing the table from the report: err = %v", err)
	}
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 2 {
		t.Fatalf("the refused publish left versions %s", outputsOf(vs))
	}
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d3", again, domain.Withdrawal{Version: 1, Reason: "it showed a token"})))
	vs, _ := h.mem.Versions(h.ctx(), id)
	if len(vs) != 3 || vs[0].WithdrawnBy != 3 || vs[1].WithdrawnBy != 0 {
		t.Errorf("versions = %+v, want the first report withdrawn by the third and the table standing", vs)
	}
	if row := publishedRow(t, h.mem.Events(id), 3); len(row.Withdrew) != 1 || row.Counts != "1 Fail · 2 Pass" {
		t.Errorf("the new report's row = %+v", row)
	}
}

func TestTheMainOutputStaysFirstWithAnIncludeInPlay(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	_, err := h.svc.Publish(h.ctx(), id, blobs.declFiles(id, d, "d0", "cases", "cases.json", goodFiles))
	if !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), "publish report first") {
		t.Fatalf("the table before the report: err = %v", err)
	}
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", includingReport(includeDoc, goodCases))))
	h.ok(h.svc.Publish(h.ctx(), id, blobs.declFiles(id, d, "d2", "cases", "cases.json", goodFiles)))
	vs, _ := h.mem.Versions(h.ctx(), id)
	if outputsOf(vs) != "report cases cases" || domain.OutputRev(vs, 3) != 2 {
		t.Errorf("versions = %s, want the table alone to make its next version", outputsOf(vs))
	}
}

func TestATurnThatPublishesAReportWithItsTableDoesNotSayAnotherOutput(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", includingReport(includeDoc, goodCases))))
	h.turnEnded(id, 1)
	h.advance(time.Hour)
	h.reopen(id)
	h.advance(time.Minute)
	again := includingReport("# Regression check\n\nAgain.\n\n![[cases]]\n", strings.Replace(goodCases, "export", "import", 1))
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d2", again)))
	h.advance(time.Minute)
	h.turnEnded(id, 2)
	if got := lastState(h, id); h.get(id).State != domain.Done || got.Reason != "published version 3" {
		t.Fatalf("state %s, reason %q, want done on the report's version", h.get(id).State, got.Reason)
	}
	h.advance(time.Hour)
	h.reopen(id)
	h.advance(time.Minute)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.declFiles(id, d, "d3", "cases", "cases.json", goodFiles)))
	h.advance(time.Minute)
	h.turnEnded(id, 3)
	if got := lastState(h, id); got.Reason != domain.ReasonAnsweredNewOutput {
		t.Errorf("reason = %q, want %q for the table alone", got.Reason, domain.ReasonAnsweredNewOutput)
	}
}

// A report that includes a table its output's newest standing version no longer shows makes that table stand again as
// a new version, even when an earlier version once held the same table.
func TestAReportIncludingATableAgainMakesItStandAgain(t *testing.T) {
	h, blobs, id := declHarness(t)
	d := declSpec(t)
	first := includingReport(includeDoc, goodCases)
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d1", first)))
	fixed := strings.Replace(goodCases, `"result":"Fail"`, `"result":"Pass","evidence":["shots/b.png"]`, 1)
	other := map[string]string{"cases.json": fixed, "shots/a.png": "a", "shots/b.png": "b"}
	in := blobs.declFiles(id, d, "d2", "cases", "cases.json", other)
	in.Withdraw = []domain.Withdrawal{{Version: 2, Reason: "the export row was wrong"}}
	h.ok(h.svc.Publish(h.ctx(), id, in))
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d3", includingReport("# Regression check\n\nThe export broke after all.\n\n![[cases]]\n", goodCases))))
	vs, _ := h.mem.Versions(h.ctx(), id)
	if outputsOf(vs) != "report cases cases report cases" {
		t.Fatalf("versions = %s, want the included table to stand again as version 5", outputsOf(vs))
	}
	if vs[4].WithdrawnBy != 0 || vs[4].Line != threeCounts {
		t.Errorf("version 5 = %+v", vs[4])
	}
	if row := publishedRow(t, h.mem.Events(id), 5); row.Counts != "1 Fail · 2 Pass" {
		t.Errorf("the task's cases stand as %q, want the table the report shows", row.Counts)
	}
	h.ok(h.svc.Publish(h.ctx(), id, blobs.publishReport(id, d, "d4", includingReport("# Regression check\n\nReworded.\n\n![[cases]]\n", goodCases))))
	if vs, _ := h.mem.Versions(h.ctx(), id); outputsOf(vs) != "report cases cases report cases report" {
		t.Errorf("versions = %s, want no new table while the standing one shows it", outputsOf(vs))
	}
}
