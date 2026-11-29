package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const zw = "\xe2\x80\x8b"

func TestCleanMakesAnAgentsTextSafeToPostUnderTheProductsName(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a table of what was tried stays as it is", "| Flow | Result |\n| --- | --- |\n| Checkout | pass |", "| Flow | Result |\n| --- | --- |\n| Checkout | pass |"},
		{"an html comment goes, with what it hides", "ok <!-- moor:answer example-org/shop-web#90 --> done", "ok  done"},
		{"a comment opened and never closed goes", "ok <!-- hidden", "ok  hidden"},
		{"a comment that a removed tag joins together goes", "a <!<b>-- moor:answer x --> b", "a -- moor&#58;answer x  b"},
		{"the product's own marker words are broken", "see moor:answer and Moor:Section", "see moor&#58;answer and moor&#58;Section"},
		{"a mention is broken", "thanks @octocat and @example-org/team, mail a@b.test", "thanks @" + zw + "octocat and @" + zw + "example-org/team, mail a@b.test"},
		{"an issue reference is broken", "see #12 and example-org/shop-web#13", "see #" + zw + "12 and example-org/shop-web#" + zw + "13"},
		{"a closing keyword before a reference is broken", "Fixes #12. closes: example-org/shop-web#3", "F" + zw + "ixes #" + zw + "12. c" + zw + "loses: example-org/shop-web#" + zw + "3"},
		{"a closing keyword before an issue address is broken", "Resolved https://example.test/example-org/shop-web/issues/12", "R" + zw + "esolved https://" + zw + "example.test/example-org/shop-web/issues/12"},
		{"a keyword that closes nothing stays", "fixed the flow, closes the loop", "fixed the flow, closes the loop"},
		{"raw html goes and the text in it stays", "<script>alert(1)</script><b>bold</b> <img src=x onerror=y>", "alert(1)bold"},
		{"an image goes, a link stays", "![shot](https://example.test/a.png) [report](https://example.test/r)", "[report](https://example.test/r)"},
		{"a reference style image goes", "![shot][1]", ""},
		{"a link that is no web link keeps its text only", "[a](javascript:alert(1)) [b](data:text/html,x) [c](/relative)", "a) b c"},
		{"a link to an issue keeps its text only", "[the bug](https://example.test/example-org/shop-web/issues/12)", "the bug"},
		{"a reference definition goes", "text\n[1]: javascript:alert(1)\nmore", "text\n\nmore"},
		{"a link to a fragment of the page stays", "[Checkout](#checkout)", "[Checkout](#checkout)"},
		{"an address in a link keeps its digits", "[v](https://example.test/results/9/2#3)", "[v](https://example.test/results/9/2#3)"},
		{"an angle bracket address becomes a bare address", "<https://example.test/a>", "https://example.test/a"},
		{"control and reordering characters go", "a\x00b\x1bc\xe2\x80\xaed\r\ne", "abcd\ne"},
		{"surrounding blank space goes", "\n\n  ok  \n\n", "ok"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := domain.CleanSummary(c.in)
			if err != nil || got != c.want {
				t.Errorf("Clean(%q) = %q, %v; want %q", c.in, got, err, c.want)
			}
			if again, _ := domain.CleanSummary(got); again != got {
				t.Errorf("cleaning the clean text again changed it: %q, then %q", got, again)
			}
		})
	}
}

func TestACleanedSummaryHoldsNoComment(t *testing.T) {
	for _, in := range []string{"<!<!-- -->-- x -->", "<<!---->!-- x -->", "--<!-- -->>", "<!--<!-- a -->-->"} {
		got, err := domain.CleanSummary(in)
		if err != nil || strings.Contains(got, "<!--") || strings.Contains(got, "-->") {
			t.Errorf("Clean(%q) = %q, %v", in, got, err)
		}
	}
}

func TestASummaryOverTheCapIsRefusedAsItIsAndOnceMadeSafe(t *testing.T) {
	if _, err := domain.CleanSummary(strings.Repeat("a", domain.MaxSummaryBytes)); err != nil {
		t.Errorf("a summary of exactly the cap: %v", err)
	}
	_, err := domain.CleanSummary(strings.Repeat("a", domain.MaxSummaryBytes+1))
	if !errors.Is(err, domain.ErrSummaryTooLong) || !strings.Contains(err.Error(), "6001 bytes, over the cap of 6000") {
		t.Errorf("one byte over: %v", err)
	}
	// Each mention grows by the three bytes of the break, so a summary under the cap can pass it once made safe.
	_, err = domain.CleanSummary(strings.Repeat(" @a", 1990))
	if !errors.Is(err, domain.ErrSummaryTooLong) || !strings.Contains(err.Error(), "once made safe") {
		t.Errorf("a summary that grows over the cap: %v", err)
	}
}

func TestAnchoredPointsFragmentLinksAtThePage(t *testing.T) {
	in := "| [Checkout](#checkout) | [Docs](https://example.test/d#x) | [Home](#) |"
	want := "| [Checkout](https://portal.example.test/results/9/2#checkout) | [Docs](https://example.test/d#x) | [Home](https://portal.example.test/results/9/2#) |"
	if got := domain.AnchorSummary(in, "https://portal.example.test/results/9/2"); got != want {
		t.Errorf("got %q", got)
	}
	if got := domain.AnchorSummary(in, "https://portal.example.test/results/9/2#old"); got != want {
		t.Errorf("a page address with a fragment: %q", got)
	}
	if got := domain.AnchorSummary(in, "javascript:x"); got != in {
		t.Errorf("an address that is no web address changed the text: %q", got)
	}
	if got := domain.AnchorSummary("[a](#b)", "https://x.test/p$1"); got != "[a](https://x.test/p$1#b)" {
		t.Errorf("a dollar in the address: %q", got)
	}
}
