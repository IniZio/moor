package web

import (
	"strings"
	"testing"
)

// styleDeclarations is what the report stylesheet declares for selector, over every rule that names it.
func styleDeclarations(selector string) string {
	var out []string
	for _, line := range strings.Split(reportStyle, "\n") {
		sel, decls, ok := strings.Cut(strings.TrimSuffix(line, "}"), "{")
		if !ok {
			continue
		}
		for _, s := range splitSelectors(sel) {
			if s == selector {
				out = append(out, decls)
			}
		}
	}
	return strings.Join(out, ";")
}

// splitSelectors cuts a selector list at its top-level commas, so the comma of :is(th,td) stays inside it.
func splitSelectors(list string) []string {
	var out []string
	depth, from := 0, 0
	for i, r := range list {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, list[from:i])
				from = i + 1
			}
		}
	}
	return append(out, list[from:])
}

// selectorsDeclaring lists the selector of every rule of the stylesheet whose declarations hold decl.
func selectorsDeclaring(decl string) []string {
	var out []string
	for _, line := range strings.Split(reportStyle, "\n") {
		if sel, decls, ok := strings.Cut(line, "{"); ok && strings.Contains(decls, decl) {
			out = append(out, sel)
		}
	}
	return out
}

func TestAReportPinsNoColumnSoNoCellEverLiesOverAnother(t *testing.T) {
	for _, c := range []struct{ selector, want string }{
		{"main", "max-width:72rem"},
		{"main>p", "max-width:56rem"},
		{"th:last-child", "border-right:0"},
		{"td:last-child", "border-right:0"},
		{"th", "background:var(--soft)"},
	} {
		if got := styleDeclarations(c.selector); !strings.Contains(got, c.want) {
			t.Errorf("%s declares %q, which lacks %q", c.selector, got, c.want)
		}
	}
	for _, decl := range []string{"position:sticky", "position:fixed", "position:absolute"} {
		if pins := selectorsDeclaring(decl); len(pins) != 0 {
			t.Errorf("the rules that declare %s are %q, want none: a cell must never lie over another", decl, pins)
		}
	}
}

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
