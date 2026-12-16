package web

import (
	"strings"
	"testing"
)

func TestAReportIsDrawnAsOnePageWithItsTablesPicturesFoldsAndStyle(t *testing.T) {
	md := "# Checkout, 5 < 6\n\n| # | Expected | Steps | Before | After | Result |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | Total | Open<br>Add | ![before](shots/a.png) | ![after](shots/b.png) | ~~fail~~ pass |\n\n" +
		"- [x] done\n\n<details>\n<summary>Logs</summary>\n\nall **green**, see [home](#checkout-5--6) and [docs](https://example.test/d)\n\n</details>\n"
	got := string(reportHTML([]byte(md), nil))
	for _, want := range []string{
		"<!doctype html>", "<title>Checkout, 5 &lt; 6</title>", "<style>", "@media (prefers-color-scheme:dark)", "overflow-x:auto",
		"<th>Expected</th>", "Open<br>Add", `<img src="shots/a.png" alt="before">`, "<del>fail</del>", `type="checkbox"`,
		"<details>", "<strong>green</strong>", `<a href="#checkout-5--6">home</a>`, `<a href="https://example.test/d" target="_blank" rel="noopener noreferrer">docs</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page lacks %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, "| --- |") || strings.Count(got, "<style>") != 1 || strings.Contains(got, "http://") || strings.Contains(got, "@import") {
		t.Errorf("the page is not one self-contained document:\n%s", got)
	}
}
