package github

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/domain"
)

func TestAPictureInAReportsTableCellIsDrawnInTheComment(t *testing.T) {
	a := &Adapter{}
	summary, err := domain.CleanReport("| # | Before | After |\n| --- | --- | --- |\n| 1 | ![before](shots/a.png)<br>caption | ![after](shots/b.png) |\n")
	if err != nil {
		t.Fatal(err)
	}
	s := domain.Section{
		Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/7", Summary: summary,
		Pictures: map[string]string{"shots/a.png": "https://github.com/example-org/shop-web/blob/c0ffee/shots/a.png?raw=true"},
	}
	body := a.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
	for _, want := range []string{
		`| 1 | <img src="https://github.com/example-org/shop-web/blob/c0ffee/shots/a.png?raw=true" alt="before" width="400"><br>caption |`,
		"[after](https://results.example/pages/7/files/shots/b.png)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
}

func TestACommentLinksTheFilesOfTheResultThroughThePortalAndDropsOtherLinks(t *testing.T) {
	a := &Adapter{}
	summary, err := domain.CleanReport("[Technical log](log.md) and [recording](shots/my-é.webm) and [up](../secret.md) and [js](javascript:alert) and [web](https://example.test/d)")
	if err != nil {
		t.Fatal(err)
	}
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://portal.example/results/7/2", Summary: summary}
	body := a.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
	for _, want := range []string{
		"[Technical log](https://portal.example/results/7/2/files/log.md)",
		"[recording](https://portal.example/results/7/2/files/shots/my-%C3%A9.webm)",
		"and up and js and [web](https://example.test/d)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "](log.md)") || strings.Contains(body, "secret") && strings.Contains(body, "](../") || strings.Contains(body, "javascript:") {
		t.Errorf("a relative or script link reached the comment:\n%s", body)
	}
}

func TestACommentOverTheLimitCutsTheLongestReportAtALineAndLinksTheWholeOne(t *testing.T) {
	a := &Adapter{}
	row := "| " + strings.Repeat("é", 90) + " | pass |\n"
	long := "| Step | Result |\n| --- | --- |\n" + strings.Repeat(row, 800)
	d := domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{
		"Big":   {Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/7", Summary: long},
		"Small": {Task: "8", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/8", Summary: "| a | b |\n| --- | --- |\n| 1 | 2 |"},
	}}
	body := a.Body(d)
	if n := utf8.RuneCountInString(body); n > 65000 {
		t.Fatalf("the comment is %d characters", n)
	}
	cut := "[read the full report](https://results.example/pages/7)"
	i := strings.Index(body, cut)
	if i < 0 || !strings.Contains(body, "| 1 | 2 |") || !strings.HasSuffix(strings.TrimSpace(body[:i+len(cut)+2]), "report](https://results.example/pages/7).") {
		t.Fatalf("the comment does not end the report with a link to it:\n%.300s", body[max(0, len(body)-600):])
	}
	text := body[:strings.Index(body, "The rest of this report")]
	if !strings.HasSuffix(text, "| pass |\n\n") {
		t.Errorf("the report is cut inside a row: %q", text[max(0, len(text)-80):])
	}
}

func TestAFailedRunIsOneLineOverTheLastReportWithItsCommitPicturesAndPage(t *testing.T) {
	last := domain.Section{
		Task: "938", Rev: "ac086b2d11f0", Version: 1, Line: "fail: 1 regression, 4 passed", URL: "https://portal.example.test/results/938/1",
		Summary:  "## Regression tests\n\n| # | After |\n| --- | --- |\n| 1 | ![after](shots/a.png) |",
		Pictures: map[string]string{"shots/a.png": "https://github.com/example-org/shop-web/blob/c0ffee/shots/a.png?raw=true"},
	}
	s := domain.Section{Task: "939", Rev: "9d41c07e55aa", Failure: "Connection lost mid-response", RunURL: "https://portal.example.test/tasks/939", Last: &last}
	d := domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"Regression check": s}}
	want := "<!-- moor:answer example-org/shop-web#90 -->\n\n<!-- moor:section spec=Regression+check rev=9d41c07e55aa -->\n" +
		"**Regression check** at `9d41c07` failed: Connection lost mid-response · [Run page](https://portal.example.test/tasks/939) · the report below is from `ac086b2`\n\n" +
		"## Regression tests\n\n| # | After |\n| --- | --- |\n| 1 | <img src=\"https://github.com/example-org/shop-web/blob/c0ffee/shots/a.png?raw=true\" alt=\"after\" width=\"400\"> |\n\n" +
		"<sub>[Result page](https://portal.example.test/results/938/1)</sub>\n"
	if got := (&Adapter{}).Body(d); got != want {
		t.Errorf("the comment is\n%s\nwant\n%s", got, want)
	}

	last.Summary = strings.Repeat("a line of the report\n", 3090)
	got := (&Adapter{}).Body(d)
	if n := utf8.RuneCountInString(got); n > maxComment || !strings.Contains(got, "failed: Connection lost") || !strings.Contains(got, "[read the full report](https://portal.example.test/results/938/1)") {
		t.Errorf("a long report under the failure makes %d characters, ending %q", n, got[max(0, len(got)-300):])
	}
}

func TestACommentWithinTheLimitIsNotCut(t *testing.T) {
	a := &Adapter{}
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/7", Summary: strings.Repeat("line\n", 2000)}
	if body := a.Body(domain.Delivery{Ref: "r#1", Sections: map[domain.SpecName]domain.Section{"A": s}}); strings.Contains(body, "left out") {
		t.Errorf("a comment under the limit was cut")
	}
}

// A report is published whole, whatever its size, and the comment is where it is cut: the agent never writes for a limit.
func TestANinetyThousandByteReportIsCutWhereTheCommentIsBuiltAndLinksTheWholeOne(t *testing.T) {
	a := &Adapter{}
	row := "| 1 | " + strings.Repeat("a", 88) + " | pass |\n"
	report := "| # | Case | Result |\n| --- | --- | --- |\n" + strings.Repeat(row, 90000/len(row)) + "\n<details>\n<summary>Logs</summary>\n\nall green\n\n</details>\n"
	summary, err := domain.CleanReport(report)
	if err != nil || len(summary) < 90000 {
		t.Fatalf("a report of %d bytes: %d kept, %v", len(report), len(summary), err)
	}
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/7", Summary: summary}
	body := a.Body(domain.Delivery{Ref: "r#1", Sections: map[domain.SpecName]domain.Section{"A": s}})
	if n := utf8.RuneCountInString(body); n > 65000 {
		t.Errorf("the comment is %d characters", n)
	}
	tail := "| pass |\n\nThe rest of this report is left out of the comment: [read the full report](https://results.example/pages/7).\n\n<sub>Build `5f0e2b1`</sub>\n"
	if !strings.HasSuffix(body, tail) {
		t.Errorf("the comment ends %q", body[max(0, len(body)-300):])
	}
}

// A report cut at publish ends with the line that links it; a comment that has to cut it again keeps that line once.
func TestAReportCutAtPublishAndAgainInTheCommentSaysItGoesOnOnce(t *testing.T) {
	a := &Adapter{}
	const link = "https://results.example/pages/7"
	lines := strings.Repeat(strings.Repeat("a", 99)+"\n", 900)
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: link, Summary: domain.CutReport(lines, domain.MaxKeptReportChars, link)}
	other := domain.Section{Task: "8", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/8", Summary: lines[:30000]}
	body := a.Body(domain.Delivery{Ref: "r#1", Sections: map[domain.SpecName]domain.Section{"A": s, "B": other}})
	if n := utf8.RuneCountInString(body); n > 65000 {
		t.Errorf("the comment is %d characters", n)
	}
	if n := strings.Count(body, "left out of the comment: [read the full report]("+link+")."); n != 1 {
		t.Errorf("the line that links report A shows %d times", n)
	}
}

func TestACutLeavesNoFoldOpen(t *testing.T) {
	a := &Adapter{}
	fold := "<details>\n<summary>Logs</summary>\n\n" + strings.Repeat(strings.Repeat("log ", 20)+"\n", 400) + "\n</details>\n"
	summary := strings.Repeat(strings.Repeat("row ", 20)+"\n", 600) + fold
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/7", Summary: summary}
	body := a.Body(domain.Delivery{Ref: "r#1", Sections: map[domain.SpecName]domain.Section{"A": s}})
	if !strings.Contains(body, "read the full report") || strings.Count(body, "<details>") != strings.Count(body, "</details>") || strings.Contains(body, "<details>") {
		t.Errorf("a fold that would not close was kept: %d opened, %d closed", strings.Count(body, "<details>"), strings.Count(body, "</details>"))
	}
}

func TestTheLastLineOfACommentAddsOnlyWhatTheReportDoesNotSay(t *testing.T) {
	const page = "https://portal.example.test/results/7/2"
	head := "<!-- moor:answer example-org/shop-web#90 -->\n\n<!-- moor:section spec=Regression+check rev=5f0e2b19c4d7 -->\n\n"
	for name, tt := range map[string]struct{ report, url, last string }{
		"neither":                     {"All good.", page, "\n<sub>Build `5f0e2b1` · [Result page](" + page + ")</sub>\n"},
		"the build":                   {"Checked `5f0e2b19`.", page, "\n<sub>[Result page](" + page + ")</sub>\n"},
		"the page":                    {"[Open it](" + page + ")", page, "\n<sub>Build `5f0e2b1`</sub>\n"},
		"both":                        {"[5f0e2b1](" + page + ")", page, ""},
		"the build in an address":     {"[Code](https://example.test/blob/5f0e2b19c4d7/a.go)", page, "\n<sub>Build `5f0e2b1` · [Result page](" + page + ")</sub>\n"},
		"another build":               {"Compared with `5f0e2b1a`.", page, "\n<sub>Build `5f0e2b1` · [Result page](" + page + ")</sub>\n"},
		"a link to a file beside it":  {"At 5f0e2b1: [log](" + page + "/files/log.md)", page, "\n<sub>[Result page](" + page + ")</sub>\n"},
		"nothing, and has no address": {"All good.", "", "\n<sub>Build `5f0e2b1`</sub>\n"},
	} {
		s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Version: 2, Line: "pass: 16 passed", URL: tt.url, Summary: tt.report}
		got := (&Adapter{}).Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"Regression check": s}})
		if want := head + tt.report + "\n" + tt.last; got != want {
			t.Errorf("a report that names %s: the comment is\n%s\nwant\n%s", name, got, want)
		}
	}
}

func TestAReportWhoseBuildIsCutOffStillNamesItWithinTheLimit(t *testing.T) {
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "ok", URL: "https://results.example/pages/7", Summary: strings.Repeat("a\n", 40000) + "Build 5f0e2b1\n"}
	got := (&Adapter{}).Body(domain.Delivery{Ref: "r#1", Sections: map[domain.SpecName]domain.Section{"A": s}})
	if n := utf8.RuneCountInString(got); n > maxComment || !strings.HasSuffix(got, "\n\n<sub>Build `5f0e2b1`</sub>\n") {
		t.Errorf("the comment is %d characters and ends %q", n, got[max(0, len(got)-200):])
	}
}
