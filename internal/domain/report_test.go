package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestCleanKeepsLineBreaksForTableCellsAndStillDropsScript(t *testing.T) {
	in := "| a | b |\n| --- | --- |\n| one<br>two<br/>three<br /> | <script>alert(1)</script><br class=x>x |"
	got, err := domain.CleanSummary(in)
	want := "| a | b |\n| --- | --- |\n| one<br>two<br>three<br> | alert(1)x |"
	if err != nil || got != want {
		t.Errorf("CleanSummary = %q, %v; want %q", got, err, want)
	}
	if again, err := domain.CleanSummary(got); err != nil || again != got {
		t.Errorf("cleaning the clean text again: %q, %v", again, err)
	}
}

func TestAReportMayRunToSixtyThousandBytesWhereASummaryStopsAtSixThousand(t *testing.T) {
	line := strings.Repeat("a", 99) + "\n"
	report := strings.Repeat(line, domain.MaxReportBytes/len(line))
	if got, err := domain.CleanReport(report); err != nil || len(got) > domain.MaxReportBytes {
		t.Errorf("a report of %d bytes: %d bytes, %v", len(report), len(got), err)
	}
	if _, err := domain.CleanReport(report + "b\n"); !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Errorf("a report one line over the cap: %v", err)
	}
	if _, err := domain.CleanSummary(strings.Repeat("a", domain.MaxSummaryBytes+1)); !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Errorf("a summary of 6001 bytes: %v", err)
	}
}

func TestCleanKeepsALinkToAFileOfTheResultAndDropsOneWithASchemeOrAWayOut(t *testing.T) {
	in := "[log](log.md) [video](shots/x.webm) [up](../secret.md) [abs](/etc/passwd) [js](javascript:alert) [file](file:///etc/passwd) [dot](./a.md) [web](https://example.test/d)"
	got, err := domain.CleanSummary(in)
	want := "[log](log.md) [video](shots/x.webm) up abs js file dot [web](https://example.test/d)"
	if err != nil || got != want {
		t.Errorf("CleanSummary = %q, %v; want %q", got, err, want)
	}
}

func TestAPictureInATableCellIsAPictureToShow(t *testing.T) {
	summary, err := domain.CleanReport("| # | Before | After |\n| --- | --- | --- |\n| 1 | ![before](shots/a.png)<br>caption | ![after](shots/b.png) |\n")
	if err != nil {
		t.Fatal(err)
	}
	m := domain.ResultManifest{Entry: "report.md", Files: []domain.ResultFile{
		{Path: "report.md", Size: 10, ContentType: "text/markdown"},
		{Path: "shots/a.png", Size: 10, ContentType: "image/png"},
		{Path: "shots/b.png", Size: 10, ContentType: "image/png"},
	}}
	var paths []string
	for _, f := range domain.PicturesToShow(summary, m) {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, " ") != "shots/a.png shots/b.png" {
		t.Errorf("picked %v from %q", paths, summary)
	}
}
