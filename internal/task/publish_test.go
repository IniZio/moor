package task_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func fxKinds(fx []task.Effect) []task.EffectKind {
	out := make([]task.EffectKind, len(fx))
	for i, e := range fx {
		out[i] = e.Kind
	}
	return out
}

func wantEffect(t *testing.T, out task.Outcome, kind task.EffectKind, version int) {
	t.Helper()
	if len(out.Effects) != 1 || out.Effects[0].Kind != kind || out.Effects[0].Version != version {
		t.Fatalf("effects = %+v, want kind %d for version %d", out.Effects, kind, version)
	}
}

func TestPublishOfATaskThatAnswersNothingKeepsItRunningUntilItsTurnEnds(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented} {
		t.Run(flow.String(), func(t *testing.T) {
			h := newHarness(t)
			id := h.reach(flow, domain.Running)
			out := h.publish(id, "d1")
			if got := h.get(id); got.State != domain.Running || len(out.Effects) != 0 || !got.EndedAt.IsZero() {
				t.Fatalf("after the publish: task = %+v, effects %v", got, out.Effects)
			}
			if k := kinds(out.Events); len(k) != 2 || k[0] != domain.KindPublished || k[1] != domain.KindState {
				t.Errorf("events = %v", k)
			}
			h.turnEnded(id, 1)
			if got := h.get(id); got.State != domain.Done || got.KeepUntil != h.clock.Now().Add(cfg.KeepWindow) || got.EndedAt.IsZero() {
				t.Fatalf("after the turn end: task = %+v", got)
			}
		})
	}
}

func TestAPublishLeavesAFreePromptRunningUntilItsTurnEnds(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.publish(id, "d1")
	h.publish(id, "d2")
	if got, n := h.get(id).State, versionCount(h, id); got != domain.Running || n != 2 {
		t.Fatalf("after two publishes: state %s, %d versions", got, n)
	}
	h.turnEnded(id, 1)
	if got, d := h.get(id).State, lastState(h, id); got != domain.Done || d.Reason != domain.ReasonPublished(2) {
		t.Fatalf("after the turn end: state %s, last move %+v", got, d)
	}
}

func versionCount(h *harness, id domain.TaskID) int {
	h.t.Helper()
	vs, err := h.mem.Versions(h.ctx(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return len(vs)
}

func TestASessionThatExitsAfterAPublishEndsTheTaskDone(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented} {
		t.Run(flow.String(), func(t *testing.T) {
			h := newHarness(t)
			id := h.reach(flow, domain.Running)
			h.publish(id, "d1")
			h.ok(h.report(id, task.Report{Kind: task.HarnessExited}))
			if got := h.get(id).State; got != domain.Done {
				t.Fatalf("state %s, want done", got)
			}
		})
	}
}

func TestPublishOfAnAnsweredEventDeliversThenDelivered(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	out := h.publish(id, "d1")
	wantEffect(t, out, task.Deliver, 1)
	if h.get(id).State != domain.Delivering {
		t.Fatalf("state = %s", h.get(id).State)
	}
	done := h.ok(h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Target: "pr 7", ExternalID: "c1", Version: 1}))
	if h.get(id).State != domain.Done || kinds(done.Events)[0] != domain.KindDelivered {
		t.Fatalf("state %s, events %v", h.get(id).State, kinds(done.Events))
	}
	var data domain.DeliveredData
	if err := json.Unmarshal(done.Events[0].Data, &data); err != nil || data.ExternalID != "c1" || data.Version != 1 {
		t.Errorf("delivered data = %+v, %v", data, err)
	}
}

func TestTheConfigDecidesWhichSourcesAreAnswered(t *testing.T) {
	h := newHarness(t)
	silent := task.New(h.mem, h.clock, task.Config{})
	id := h.id("ev")
	h.ok(silent.StartByEvent(h.ctx(), h.evIn(id, "acme/app#7", "abc")))
	h.ok(silent.Report(h.ctx(), id, task.Report{Kind: task.SlotTaken, Runner: "r1"}))
	h.ok(silent.Report(h.ctx(), id, task.Report{Kind: task.PartsUp, Run: 1}))
	out := h.ok(silent.Publish(h.ctx(), id, task.PublishInput{Line: "l", EntryURL: "u", Digest: "d1"}))
	h.ok(silent.Report(h.ctx(), id, task.Report{Kind: task.TurnEnded, Run: 1, Turn: 1}))
	if h.get(id).State != domain.Done || len(out.Effects) != 0 {
		t.Errorf("an event of a source nobody answers: state %s, effects %v", h.get(id).State, out.Effects)
	}
}

func TestSameDigestTwiceIsOneVersion(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	h.publish(id, "d1")
	before := len(h.mem.Events(id))
	again := h.publish(id, "d1")
	versions, _ := h.mem.Versions(h.ctx(), id)
	if len(versions) != 1 || len(again.Events) != 0 || len(h.mem.Events(id)) != before {
		t.Fatalf("versions %d, events %d", len(versions), len(h.mem.Events(id))-before)
	}
	wantEffect(t, again, task.Deliver, 1)
}

func TestPublishRefusals(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	for name, in := range map[string]task.PublishInput{
		"no digest": {Line: "l", EntryURL: "u"},
		"no url":    {Line: "l", Digest: "d"},
	} {
		if _, err := h.svc.Publish(h.ctx(), id, in); !errors.Is(err, task.ErrBadInput) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	h.publish(id, "d1")
	if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "l", EntryURL: "u", Digest: "d2"}); !refused(err) {
		t.Errorf("a new publish while delivering: err = %v", err)
	}
	if v, _ := h.mem.Versions(h.ctx(), id); len(v) != 1 {
		t.Errorf("versions = %d", len(v))
	}
}

func TestReviewPromptPath(t *testing.T) {
	h := newHarness(t)
	id := h.start(domain.Answering, "check it")
	h.running(id)

	first := h.publish(id, "d1")
	wantEffect(t, first, task.SendReviewTurn, 1)
	if got := h.get(id); got.State != domain.Running || kinds(first.Events)[0] != domain.KindPublished || len(first.Events) != 1 {
		t.Fatalf("after the first publish: state %s, events %v", got.State, kinds(first.Events))
	}

	replay := h.publish(id, "d1")
	wantEffect(t, replay, task.SendReviewTurn, 1)
	if len(replay.Events) != 0 {
		t.Error("a repeated first publish wrote events")
	}

	second := h.publish(id, "d2")
	wantEffect(t, second, task.Deliver, 2)
	if h.get(id).State != domain.Delivering {
		t.Fatalf("state = %s", h.get(id).State)
	}
	if late := h.publish(id, "d1"); len(late.Effects) != 0 || len(late.Events) != 0 {
		t.Errorf("a late repeat of the first version: %+v", late)
	}

	h.ok(h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Target: "pr 7", ExternalID: "c1", Version: 2}))
	h.ok(h.svc.Steer(h.ctx(), id))
	third := h.publish(id, "d3")
	wantEffect(t, third, task.Deliver, 3)
}

func TestReviewPromptOnAnyKindOfTask(t *testing.T) {
	cases := []struct {
		flow     domain.Flow
		accepted domain.State
	}{
		{domain.Plain, domain.Running},
		{domain.Evented, domain.Running},
		{domain.Answering, domain.Delivering},
	}
	for _, c := range cases {
		t.Run(c.flow.String(), func(t *testing.T) {
			h := newHarness(t)
			id := h.start(c.flow, "check it")
			h.running(id)
			wantEffect(t, h.publish(id, "d1"), task.SendReviewTurn, 1)
			if got := h.get(id).State; got != domain.Running {
				t.Fatalf("after the first publish: state %s", got)
			}
			second := h.publish(id, "d2")
			if got := h.get(id).State; got != c.accepted || len(second.Effects) != btoi(c.accepted == domain.Delivering) {
				t.Fatalf("after the second publish: state %s, effects %v", got, second.Effects)
			}
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestNoReviewStepWithoutAReviewPrompt(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
		t.Run(flow.String(), func(t *testing.T) {
			h := newHarness(t)
			id := h.reach(flow, domain.Running)
			out := h.publish(id, "d1")
			if flow != domain.Answering {
				h.turnEnded(id, 1)
			}
			if slices.Contains(fxKinds(out.Effects), task.SendReviewTurn) || h.get(id).State == domain.Running {
				t.Fatalf("state %s, effects %v", h.get(id).State, fxKinds(out.Effects))
			}
		})
	}
}

func TestDeliveredIsRefusedForATaskThatAnswersNothing(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented} {
		h := newHarness(t)
		id := h.reach(flow, domain.Running)
		h.publish(id, "d1")
		if _, err := h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Version: 1}); !refused(err) {
			t.Errorf("%s: err = %v", flow, err)
		}
	}
}

func TestDeliveredRefusals(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	h.publish(id, "d1")
	if _, err := h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Version: 2}); !refused(err) {
		t.Errorf("a delivery for a version that does not exist: err = %v", err)
	}
	if h.get(id).State != domain.Delivering {
		t.Error("a refused delivery moved the task")
	}
}

func TestDeliveringIsRetriedByPublishReplay(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Delivering)
	wantEffect(t, h.publish(id, "d1"), task.Deliver, 1)
	h.ok(h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Version: 1}))
	if out := h.publish(id, "d1"); len(out.Effects) != 0 {
		t.Errorf("a done task owes nothing: %+v", out.Effects)
	}
}

func TestPublishKeepsThePageWithItsVersionAndOnlyThere(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	page := []byte("<h1>It works</h1>")
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/1", Digest: "d1", Page: page}))
	got, err := h.mem.Page(h.ctx(), id, 1)
	if err != nil || string(got.Inline) != string(page) {
		t.Fatalf("page = %q, %v", got.Inline, err)
	}
	if _, err := h.mem.Page(h.ctx(), id, 2); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a version that does not exist: err = %v", err)
	}
}

func TestTheEntryURLNamesItsVersionWhereItAsksForIt(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "l", EntryURL: "https://portal.example/results/x/{version}", Digest: "d1"}))
	v, _ := h.mem.Versions(h.ctx(), id)
	if len(v) != 1 || v[0].EntryURL != "https://portal.example/results/x/1" {
		t.Fatalf("versions = %+v", v)
	}
	h.ok(h.svc.Steer(h.ctx(), id))
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "l", EntryURL: "https://portal.example/results/x/{version}", Digest: "d2"}))
	if v, _ := h.mem.Versions(h.ctx(), id); v[1].EntryURL != "https://portal.example/results/x/2" {
		t.Fatalf("second version = %+v", v[1])
	}
}

func TestPublishKeepsTheSummaryMadeSafeWithTheVersionAndItsRow(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "ok", Summary: "| a |\n| --- |\n<!-- hidden -->\n| @octocat |", EntryURL: "https://pages.example/{version}", Digest: "d1"}))
	versions, err := h.mem.Versions(h.ctx(), id)
	want := "| a |\n| --- |\n\n| @\xe2\x80\x8boctocat |"
	if err != nil || len(versions) != 1 || versions[0].Summary != want {
		t.Fatalf("versions %+v, %v, want the summary %q", versions, err, want)
	}
	rows := h.mem.Events(id)
	var published domain.PublishedData
	for _, r := range rows {
		if r.Kind == domain.KindPublished {
			_ = json.Unmarshal(r.Data, &published)
		}
	}
	if published.Summary != want {
		t.Errorf("the published row holds %q", published.Summary)
	}
}

func TestPublishKeepsFoldsAndRefusesBrokenOnesWithNoVersion(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	_, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "ok", Summary: "<details><summary>a</summary>b", EntryURL: "https://pages.example/{version}", Digest: "d1"})
	if !errors.Is(err, task.ErrBadInput) || !errors.Is(err, domain.ErrSummaryFolds) {
		t.Fatalf("got %v", err)
	}
	if versions, _ := h.mem.Versions(h.ctx(), id); len(versions) != 0 {
		t.Fatalf("%d versions after a refusal", len(versions))
	}
	const kept = "<details><summary>a</summary>b</details>"
	if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "ok", Summary: kept + "<script>x</script>", EntryURL: "https://pages.example/{version}", Digest: "d2"}); err != nil {
		t.Fatal(err)
	}
	if versions, _ := h.mem.Versions(h.ctx(), id); len(versions) != 1 || versions[0].Summary != kept+"x" {
		t.Errorf("versions %+v", versions)
	}
}

func TestPublishOfALongReportKeepsTheTextCutToTheBoundAndThePageWhole(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	const fold = "<details><summary>step</summary>\nthe step ran and its output follows\n</details>\n"
	report := "# Report\n\n" + strings.Repeat(fold, 300000/len(fold)) + "| the last row | ok |\n"
	if len(report) < 300000 {
		t.Fatalf("the report is %d bytes", len(report))
	}
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "ok", Summary: report, Report: true, Page: []byte(report), EntryURL: "https://pages.example/{version}", Digest: "d1"}))
	versions, err := h.mem.Versions(h.ctx(), id)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions %+v, %v", versions, err)
	}
	var published domain.PublishedData
	for _, r := range h.mem.Events(id) {
		if r.Kind == domain.KindPublished {
			_ = json.Unmarshal(r.Data, &published)
		}
	}
	wantCutReport(t, "the version", report, versions[0].Summary, "https://pages.example/1")
	wantCutReport(t, "the published event", report, published.Summary, "https://pages.example/1")
	page, err := h.mem.Page(h.ctx(), id, 1)
	if err != nil || string(page.Inline) != report {
		t.Errorf("the page is %d bytes of the %d, %v", len(page.Inline), len(report), err)
	}
}

// wantCutReport checks that kept is report cut to the bound, at the end of a whole line, with its folds balanced, and
// ends with one line that says the rest is left out and links the whole report at link.
func wantCutReport(t *testing.T, where, report, kept, link string) {
	t.Helper()
	if n := utf8.RuneCountInString(kept); n == 0 || n > domain.MaxKeptReportChars {
		t.Errorf("%s keeps %d characters, want 1 to %d", where, n, domain.MaxKeptReportChars)
	}
	notice := "\n\nThe rest of this report is left out of the comment: [read the full report](" + link + ")."
	if !strings.HasSuffix(kept, notice) || strings.Count(kept, "The rest of this report") != 1 {
		t.Errorf("%s keeps text that does not end with the one line that links the whole report: %q", where, kept[max(0, len(kept)-200):])
	}
	kept = strings.TrimSuffix(kept, notice)
	if !strings.HasPrefix(report, kept+"\n") {
		t.Errorf("%s keeps text that does not end on a whole line of the report", where)
	}
	if opened, closed := strings.Count(kept, "<details>"), strings.Count(kept, "</details>"); opened == 0 || opened != closed {
		t.Errorf("%s keeps %d details opened and %d closed", where, opened, closed)
	}
}

func TestPublishRefusesABlockedCaseWithNoSectionAndMakesNoVersion(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	_, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "blocked: one", Summary: "| Case | Steps | Result |\n|---|---|---|\n| `teacher-preview` | not run | Blocked |\n", EntryURL: "https://pages.example/{version}", Digest: "d1"})
	if !errors.Is(err, task.ErrBadInput) || !errors.Is(err, domain.ErrCaseTable) {
		t.Fatalf("got %v", err)
	}
	if versions, _ := h.mem.Versions(h.ctx(), id); len(versions) != 0 {
		t.Fatalf("%d versions after a refusal", len(versions))
	}
}

func TestAPublishedReportKeepsItsTextWithTheCountsLineInTheTasksWordsOnTop(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	report := "## Web\n\n| Case | Result |\n|---|---|\n| a | Pass |\n| b | Regression |\n"
	words := domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Regression", Outcome: domain.OutcomeFail}}
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "fail: b", Summary: report, Report: true, Page: []byte(report), EntryURL: "https://pages.example/{version}", Digest: "d1", Words: words}))
	versions, err := h.mem.Versions(h.ctx(), id)
	if err != nil || len(versions) != 1 || versions[0].Summary != "2 cases · 1 Pass · 1 Regression\n\n"+strings.TrimSpace(report) {
		t.Fatalf("versions %+v, %v", versions, err)
	}
}

func TestAPublishedReportRecordsHowItsCasesCameOutForAListToShow(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	report := "## Web\n\n| Case | Result |\n|---|---|\n| a | Pass |\n| b | Regression |\n| c | Pass |\n"
	words := domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Regression", Outcome: domain.OutcomeFail}}
	h.ok(h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "fail: b", Summary: report, Report: true, Page: []byte(report), EntryURL: "https://pages.example/{version}", Digest: "d1", Words: words}))
	got := publishedRow(t, h.mem.Events(id), 1)
	if got.Counts != "1 Regression · 2 Pass" || got.Worst != domain.OutcomeFail {
		t.Errorf("counts %q, worst %q, want \"1 Regression · 2 Pass\", fail", got.Counts, got.Worst)
	}
}

func TestPublishRefusesASummaryOverTheCapAndMakesNoVersion(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	_, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "ok", Summary: strings.Repeat("a", domain.MaxSummaryBytes+1), EntryURL: "https://pages.example/{version}", Digest: "d1"})
	if !errors.Is(err, task.ErrBadInput) || !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Fatalf("got %v", err)
	}
	if versions, _ := h.mem.Versions(h.ctx(), id); len(versions) != 0 || h.get(id).State != domain.Running {
		t.Errorf("%d versions, task %s", len(versions), h.get(id).State)
	}
}
