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

func TestAReportOfAnySizeIsCleanedWholeWhereASummaryStopsAtSixThousand(t *testing.T) {
	line := strings.Repeat("a", 99) + "\n"
	report := strings.Repeat(line, 900)
	if got, err := domain.CleanReport(report); err != nil || got != strings.TrimSpace(report) {
		t.Errorf("a report of %d bytes: %d bytes kept, %v", len(report), len(got), err)
	}
	if _, err := domain.CleanSummary(strings.Repeat("a", domain.MaxSummaryBytes+1)); !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Errorf("a summary of 6001 bytes: %v", err)
	}
}

func TestAReportWhoseFoldsAreBrokenIsRefusedInTheWordsOfAReport(t *testing.T) {
	_, err := domain.CleanReport("<details>never closed")
	if !errors.Is(err, domain.ErrSummaryFolds) || err.Error() != "the report's folds are broken: <details> is never closed" {
		t.Errorf("got %v", err)
	}
	if _, err := domain.CleanSummary("<details>never closed"); err == nil || err.Error() != "the summary's folds are broken: <details> is never closed" {
		t.Errorf("a summary's refusal changed: %v", err)
	}
}

func TestCutSummaryKeepsWholeLinesAndLeavesNoFoldOpen(t *testing.T) {
	fold := "<details>\n<summary>Logs</summary>\n\nall green\n\n</details>\n"
	cases := map[string]struct {
		in   string
		n    int
		want string
	}{
		"fits":                  {"one\ntwo\n", 100, "one\ntwo\n"},
		"cuts at the last line": {"one\ntwo\nthree\n", 10, "one\ntwo"},
		"no line fits":          {"abcdefgh\nij\n", 5, ""},
		"counts characters":     {"éééé\nab\n", 6, "éééé"},
		"a fold that closes":    {"intro\n" + fold + "tail\n", len("intro\n" + fold + "tai"), "intro\n" + strings.TrimSuffix(fold, "\n")},
		"a fold left open":      {"intro\n" + fold + "tail\n", len("intro\n<details>\n<summary>Logs</summary>\n\nall gre"), "intro"},
		"two folds, one open":   {fold + "mid\n" + fold, len(fold + "mid\n<details>\n<summary>Logs</summary>\n"), fold + "mid"},
	}
	for name, c := range cases {
		if got := domain.CutSummary(c.in, c.n); got != c.want {
			t.Errorf("%s: CutSummary(%q, %d) = %q, want %q", name, c.in, c.n, got, c.want)
		}
	}
}

func TestCutReportEndsWithOneLineThatLinksTheWholeReport(t *testing.T) {
	const link = "https://pages.example/7"
	notice := "The rest of this report is left out of the comment: [read the full report](" + link + ")."
	report := "# Report\n\nrow one\nrow two\n" + strings.Repeat("row three ", 20) + "\n"
	kept := "# Report\n\nrow one\n\n" + notice
	cases := map[string]struct {
		in, link string
		n        int
		want     string
	}{
		"fits":                           {report, link, 1000, report},
		"cut at a line":                  {report, link, len(kept), kept},
		"no link":                        {report, "", len("# Report\n\nrow one\n\nThe rest of this report is left out of the comment."), "# Report\n\nrow one\n\nThe rest of this report is left out of the comment."},
		"cut again keeps one line":       {"# Report\n\nrow one\nrow two\n\n" + notice, link, len(kept), kept},
		"a first line that does not fit": {strings.Repeat("a", 500) + "\nrow two\n", link, 300, notice},
	}
	for name, c := range cases {
		if got := domain.CutReport(c.in, c.n, c.link); got != c.want {
			t.Errorf("%s: CutReport(%q, %d) = %q, want %q", name, c.in, c.n, got, c.want)
		}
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
