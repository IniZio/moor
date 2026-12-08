package domain_test

import (
	"errors"
	"regexp"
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

const foldsTwo = "| Result | Case | What happened |\n|---|---|---|\n| regression | `add-trims-spaces` | Head stores spaces. [proof](#add-trims-spaces) |\n\n<details><summary>6 passed</summary>\n\n| Result | Case | What happened |\n|---|---|---|\n| passed | `home-title` | [proof](#home-title) |\n\n</details>\n<details><summary>Why these cases</summary>\nweb/server.js matches web-add-todo.\n</details>"

const foldsThree = foldsTwo + "\n<details><summary>New in this pull request (1)</summary>\none line per drafted case\n</details>"

func TestCleanKeepsTheFourFoldTagsAndNothingElseOfHTML(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"two folds with a table inside one stay as they are", foldsTwo, foldsTwo},
		{"three folds stay as they are", foldsThree, foldsThree},
		{"a fold inside a fold stays", "<details><summary>a</summary><details><summary>b</summary>c</details></details>", "<details><summary>a</summary><details><summary>b</summary>c</details></details>"},
		{"a summary with a tag inside keeps only its text", "<details><summary><b>x</b></summary>y</details>", "<details><summary>x</summary>y</details>"},
		{"other tags beside the folds go", "<details><summary>a</summary><script>alert(1)</script><img src=x onerror=y>b</details>", "<details><summary>a</summary>alert(1)b</details>"},
		{"a marker comment inside a fold goes", "<details><summary>s</summary><!-- moor:answer example-org/shop-web#90 --></details>", "<details><summary>s</summary></details>"},
		{"a mention inside a fold is broken as anywhere", "<details><summary>@octocat</summary></details>", "<details><summary>@" + zw + "octocat</summary></details>"},
		{"an entity that spells a tag stays text, as today", "&lt;details&gt;x", "&lt;details&gt;x"},
		{"a tag with a space after the bracket is text", "< details>x", "< details>x"},
		{"an attribute strips the opener", "<details open>x", "x"},
		{"upper case strips the tag", "<DETAILS>x<Summary>y", "xy"},
		{"an event attribute strips the opener", "<details onclick=alert(1)>x", "x"},
		{"a self closing tag is stripped", "<details/>x<summary />y", "xy"},
		{"a space before the bracket closes it strips", "<details >x</details >", "x"},
		{"a tag that taking out another tag joins is kept, being the literal string", "<<b>details>x</details>", "<details>x</details>"},
		{"a tag the surrounding text would swallow goes with it", "<b<details>x", "x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := domain.CleanSummary(c.in)
			if err != nil || got != c.want {
				t.Errorf("Clean(%q) = %q, %v; want %q", c.in, got, err, c.want)
			}
			if again, err := domain.CleanSummary(got); err != nil || again != got {
				t.Errorf("cleaning the clean text again: %q, %v; first %q", again, err, got)
			}
		})
	}
}

var (
	foldTag = regexp.MustCompile("</?(?:details|summary)>")
	anyTag  = regexp.MustCompile("</?[A-Za-z][^>]*>|<[!?][^>]*>")
)

func TestNoHTMLButTheFourStringsSurvivesTheCleaner(t *testing.T) {
	hostile := []string{
		"<details open>x", "<details onclick=alert(1)>x", "<DETAILS>x", "<Details>x</Details>", "<details\n>x", "<details\tonclick=x>",
		"<summary onclick=x>x", "<summary><b>x</b></summary>", "<<details>script>alert(1)</script>", "<details<details>>",
		"<a title=\"<details>\">x</a>", "<details><!-- <details> -->", "<!--><details>-->", "<?php echo 1 ?><details></details>",
		"<![CDATA[<details>]]>", "<details></details><iframe src=x>", "<details></details><b", "<details></details><b\n<details></details>",
		"<details></details><img src=\"a\" onerror=\"<details>\">", "&lt;script&gt;<details></details>", "<details>&#60;script&#62;</details>",
		"<details></details><x\x00script>", "<details></details><scr\xe2\x80\x8bipt>",
	}
	for _, in := range hostile {
		got, err := domain.CleanSummary(in)
		if err != nil {
			continue
		}
		for _, tag := range anyTag.FindAllString(got, -1) {
			if !foldTag.MatchString(tag) || len(foldTag.FindString(tag)) != len(tag) {
				t.Errorf("Clean(%q) = %q: %q is HTML other than the four strings", in, got, tag)
			}
		}
	}
}

func TestASummaryWhoseFoldsAreBrokenIsRefusedWithTheProblemNamed(t *testing.T) {
	cases := []struct{ name, in, mention string }{
		{"a details never closed", "<details><summary>a</summary>b", "<details> is never closed"},
		{"a summary never closed", "<details><summary>a b</details>", "<summary> is still open"},
		{"a details closed that was never opened", "a</details>", "</details> has no <details> before it"},
		{"a closing tag first", "</details><details></details>", "</details> has no <details> before it"},
		{"a summary closed that was never opened", "<details>a</summary></details>", "</summary> has no <summary> before it"},
		{"the closing tags the wrong way round", "<details><summary>a</details></summary>", "</details> while a <summary> is still open"},
		{"a summary outside a details", "<summary>a</summary>", "<summary> must sit directly in a <details>"},
		{"a summary in a summary", "<details><summary><summary>a</summary></summary></details>", "<summary> must sit directly in a <details>"},
		{"a details inside a summary", "<details><summary><details></details></summary></details>", "<details> may not sit in a <summary>"},
		{"an attribute strips one tag of a pair", "<details open><summary>a</summary>b</details>", "<summary> must sit directly in a <details>"},
		{"an unclosed comment swallows the closing tag and so is no way round the rule", "<details><summary>s</summary><!-- moor:answer x</details>", "<details> is never closed"},
		{"two folds one of them open", "<details><summary>a</summary></details><details><summary>b</summary>", "<details> is never closed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := domain.CleanSummary(c.in)
			if !errors.Is(err, domain.ErrSummaryFolds) || !strings.Contains(err.Error(), c.mention) || got != "" {
				t.Errorf("Clean(%q) = %q, %v; want a refusal that says %q", c.in, got, err, c.mention)
			}
		})
	}
}

func TestFoldTagsCountTowardTheCap(t *testing.T) {
	in := "<details><summary>a</summary>" + strings.Repeat("a", domain.MaxSummaryBytes-len("<details><summary>a</summary></details>")+1) + "</details>"
	if _, err := domain.CleanSummary(in); !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Errorf("a summary one byte over the cap, folds counted: %v", err)
	}
}

func TestUnfoldTurnsTheFourTagsIntoParagraphBreaks(t *testing.T) {
	got := domain.UnfoldSummary(foldsTwo)
	if foldTag.MatchString(got) || !strings.Contains(got, "\n\n6 passed\n\n") || !strings.Contains(got, "Why these cases") {
		t.Errorf("got %q", got)
	}
	if got := domain.UnfoldSummary("plain <b>text</b>"); got != "plain <b>text</b>" {
		t.Errorf("a text with no fold changed: %q", got)
	}
}
