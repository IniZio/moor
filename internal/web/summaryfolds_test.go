package web

import (
	"strings"
	"testing"
)

func TestTheRunPageKeepsTheTextOfAFoldedSummaryAndDrawsNoFoldTag(t *testing.T) {
	md := "| a |\n|---|\n| [x](#x) |\n\n<details><summary>6 passed</summary>\n\n| b |\n|---|\n| c |\n\n</details>\n<details><summary>Why these cases</summary>\nbecause of the files\n</details>"
	got := summaryHTML(md, "https://results.example/9/v1", nil)
	for _, want := range []string{"6 passed", "Why these cases", "because of the files", "<td>c</td>", "https://results.example/9/v1#x"} {
		if !strings.Contains(got, want) {
			t.Errorf("the page lacks %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"<details", "</details", "<summary", "&lt;details", "raw HTML omitted"} {
		if strings.Contains(got, bad) {
			t.Errorf("the page holds %q:\n%s", bad, got)
		}
	}
}

func TestACheckOfNotesNamesABrokenFoldAndLetsABalancedOneBy(t *testing.T) {
	if msg := checkNotes("<details><summary>a</summary>b", nil); !strings.Contains(msg, "<details> is never closed") {
		t.Errorf("an unclosed fold: %q", msg)
	}
	if msg := checkNotes("</details><details>", nil); !strings.Contains(msg, "</details> has no <details> before it") {
		t.Errorf("a closing tag first: %q", msg)
	}
	if msg := checkNotes("<details><summary>a</summary>b</details>", nil); msg != "" {
		t.Errorf("a balanced fold: %q", msg)
	}
}
