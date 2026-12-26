package answer_test

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// reportIncludingCases publishes index.md, which includes the cases table, with data as cases.json beside it.
func (r *specRig) reportIncludingCases(id domain.TaskID, digest, data string) {
	r.t.Helper()
	m := &domain.ResultManifest{Entry: "index.md"}
	for _, f := range []struct{ path, body string }{{"index.md", "# Checks\n\n![[cases]]\n"}, {"cases.json", data}} {
		sum := domain.BlobSum(sha256.Sum256([]byte(f.body)))
		r.blobs[domain.ResultBlobKey(id, sum)] = []byte(f.body)
		m.Files = append(m.Files, domain.ResultFile{Path: f.path, Size: int64(len(f.body)), Sum: sum, ContentType: "text/plain"})
	}
	in := task.PublishInput{Line: "pass: all good", Summary: "# Checks\n\n![[cases]]\n", Report: true, EntryURL: "https://results.example/{version}", Digest: digest, Manifest: m}
	if _, err := r.svc.Publish(context.Background(), id, in); err != nil {
		r.t.Fatal(err)
	}
}

func TestCheckFailsOnAFailRowOfAnIncludedTable(t *testing.T) {
	r := newSpecRig(t, domain.TaskSpec{Outputs: reportAndCases(t)})
	id := r.queued("evidence", "")
	r.start(id)
	r.reportIncludingCases(id, "d1", `[{"case":"login","result":"Pass"},{"case":"export","result":"Fail"}]`)
	got := r.checks.only(t).check
	if got.Conclusion != domain.CheckFailure || got.ResultURL != "https://results.example/1" {
		t.Errorf("check %+v, want failure from the Fail row, on the report's page", got)
	}
}

func TestThePublishRulesTellOfTheIncludeOnlyWhenATableIsDeclared(t *testing.T) {
	const include = "![[cases]]"
	r := newSpecRig(t, domain.TaskSpec{Outputs: reportAndCases(t)})
	rules, err := r.svc.PublishRules(context.Background(), r.running("evidence"))
	if err != nil || !strings.Contains(rules, include) {
		t.Errorf("rules of a task that declares a table: %q, %v", rules, err)
	}
	pages, errs := domain.DeclareOutputs([]domain.OutputDecl{{Name: "report", Type: domain.OutputPage}, {Name: "notes", Type: domain.OutputPage}}, "")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	r = newSpecRig(t, domain.TaskSpec{Outputs: pages})
	rules, err = r.svc.PublishRules(context.Background(), r.running("evidence"))
	if err != nil || strings.Contains(rules, "![[") {
		t.Errorf("rules of a task that declares no table: %q, %v", rules, err)
	}
}
