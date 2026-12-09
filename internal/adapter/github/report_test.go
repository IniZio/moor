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
		"[after](https://results.example/pages/7)",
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

func TestACommentWithinTheLimitIsNotCut(t *testing.T) {
	a := &Adapter{}
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Line: "ok", URL: "https://results.example/pages/7", Summary: strings.Repeat("line\n", 2000)}
	if body := a.Body(domain.Delivery{Ref: "r#1", Sections: map[domain.SpecName]domain.Section{"A": s}}); strings.Contains(body, "left out") {
		t.Errorf("a comment under the limit was cut")
	}
}
