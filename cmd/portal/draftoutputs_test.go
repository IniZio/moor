package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// savedWords is the results block the saved version of the dependency check writes its case tables in.
const savedWords = "results:\n  Upgraded: pass\n  Held back: fail\n"

// draftOutputs is the outputs and check a draft adds in place of the saved version's results.
const draftOutputs = `outputs:
  report: { type: page }
  cases:
    type: table
    columns:
      case:     { type: text, unique: true }
      evidence: { type: files, required_when: { result: Pass } }
      result:
        type: choice
        of: { Pass: pass, Looks off: look, Fail: fail, Blocked: blocked }
      reason:   { type: text, required_when: { result: Blocked } }
check:
  from: cases.result
`

// publishArm uploads files to the rig's blob store and publishes them as output of task id through the answer service,
// as the publish tool's call arrives there.
func (r *tryRig) publishArm(id, output string, files []file, summary string) error {
	r.t.Helper()
	ctx := context.Background()
	m := &domain.ResultManifest{Entry: files[0].path}
	for _, f := range files {
		sum := domain.BlobSum(sha256.Sum256([]byte(f.body)))
		up, err := r.cfg.blobStore.PresignPut(ctx, domain.ResultBlobKey(domain.TaskID(id), sum), int64(len(f.body)), sum, time.Minute)
		if err != nil {
			r.t.Fatal(err)
		}
		put, _ := http.NewRequestWithContext(ctx, http.MethodPut, up.URL, strings.NewReader(f.body))
		for k, v := range up.Header {
			put.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(put)
		if err != nil || res.StatusCode != http.StatusOK {
			r.t.Fatalf("upload %s: %v %v", f.path, res, err)
		}
		_ = res.Body.Close()
		m.Files = append(m.Files, domain.ResultFile{Path: f.path, Size: int64(len(f.body)), Sum: sum, ContentType: f.kind})
	}
	in := task.PublishInput{
		Output: output, Line: "ok", Summary: summary, Report: summary != "", Digest: output + files[0].body, Manifest: m,
		EntryURL: "https://portal.example.test/results/" + id + "/" + task.EntryURLVersion,
	}
	if _, err := r.portal.answers.Publish(ctx, domain.TaskID(id), in); err != nil {
		return fmt.Errorf("publish %s: %w", output, err)
	}
	return nil
}

// newestPublished is the data of the newest published row of task id.
func (r *tryRig) newestPublished(id string) domain.PublishedData {
	r.t.Helper()
	_, db := r.app.tasks()
	rows, err := db.EventsAfter(context.Background(), domain.TaskID(id), 0, 1000)
	if err != nil {
		r.t.Fatal(err)
	}
	var got domain.PublishedData
	for _, row := range rows {
		if row.Kind == domain.KindPublished {
			got = domain.PublishedData{}
			if err := json.Unmarshal(row.Data, &got); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	return got
}

// A Try of an unsaved draft publishes its candidate under the draft's outputs and check, and its baseline under the saved
// version's result words.
func TestADraftTryPublishesUnderTheDraftsOutputsAndTheBaseUnderTheSavedWords(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", withStore(t))
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": dependencySpec + savedWords})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)
	mia.call(draftTry(dependencySpec+draftOutputs)).has(t, http.StatusCreated, `"url":"/tries/1"`)
	arms := r.byArm("1")
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	cand, base := string(arms["cand"].ID), string(arms["base"].ID)
	h.running(cand)
	h.running(base)

	if err := r.publishArm(cand, "report", []file{{"report.md", "text/markdown; charset=utf-8", "# Run\n"}}, "# Run\n"); err != nil {
		t.Fatalf("the report: %v", err)
	}
	blocked := `[{"case":"a","result":"Fail"},{"case":"b","result":"Fail"},{"case":"c","result":"Blocked"}]`
	err := r.publishArm(cand, "cases", []file{{"cases.json", "application/json", blocked}}, "")
	if err == nil || !strings.Contains(err.Error(), "row 3 has no reason, which is required when result is Blocked") {
		t.Fatalf("a Blocked row with no reason answered %v, want the row and the rule", err)
	}
	good := `[{"case":"a","result":"Fail"}]`
	if err := r.publishArm(cand, "cases", []file{{"cases.json", "application/json", good}}, ""); err != nil {
		t.Fatalf("one Fail row: %v", err)
	}
	if got := r.newestPublished(cand); got.Output != "cases" || got.Counts != "1 Fail" || got.Worst != domain.OutcomeFail {
		t.Errorf("the cases version counts %q, worst %q, want 1 Fail, fail", got.Counts, got.Worst)
	}

	table := "| Case | What happened | Result |\n|---|---|---|\n| `left-pad` | 2.0 | Upgraded |\n"
	if err := r.publishArm(base, "", []file{{"report.md", "text/markdown; charset=utf-8", table}}, table); err != nil {
		t.Fatalf("the baseline in the saved words: %v", err)
	}
	if got := r.newestPublished(base); got.Counts != "1 Upgraded" || got.Worst != domain.OutcomePass {
		t.Errorf("the baseline counts %q, worst %q, want 1 Upgraded, pass", got.Counts, got.Worst)
	}
}
