package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// MaxSummaryBytes caps a summary, as the agent wrote it and again once it is made safe.
const MaxSummaryBytes = 6000

// ErrSummaryTooLong is the reason a summary is refused.
var ErrSummaryTooLong = errors.New("the summary is too long")

// summaryZeroWidth, U+200B, breaks what a platform would turn into a mention, reference or closing keyword.
const summaryZeroWidth = "\xe2\x80\x8b"

var (
	summaryHTMLComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	summaryHTMLTag      = regexp.MustCompile(`</?[A-Za-z][^>]*>|<[!?][^>]*>`)
	summaryAutolink     = regexp.MustCompile(`<(https?://[^>\s]+)>`)
	summaryImage        = regexp.MustCompile(`!\[[^\]]*\](?:\([^)]*\)|\[[^\]]*\])`)
	summaryDefinition   = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:.*$`)
	summaryLink         = regexp.MustCompile(`\[([^\]]*)\]\(\s*<?([^)\s>]*)>?(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	summaryForged       = regexp.MustCompile(`(?i)moor:(answer|section)`)
	summaryClosing      = regexp.MustCompile(`(?i)\b(close[sd]?|fix(?:e[sd])?|resolve[sd]?)(\s*:?\s*)(#\d|https?://\S*/(?:issues|pull)/\d|[\w.-]+/[\w.-]+#\d)`)
	summaryIssueURL     = regexp.MustCompile(`^https?://\S*/(?:issues|pull)/\d`)
	summaryReference    = regexp.MustCompile(`(^|[^&])#(\d)`)
	summaryMention      = regexp.MustCompile(`(^|\W)@([A-Za-z0-9_])`)
	summaryProtected    = regexp.MustCompile(`\]\([^)\s]*\)|https?://[^\s<>()\]]+`)
	summaryFragmentLink = regexp.MustCompile(`\]\(#([^)\s]*)\)`)
	summaryFragmentOK   = regexp.MustCompile(`^#[A-Za-z0-9._~%:/-]*$`)
)

// CleanSummary makes the agent's summary safe to post under the product's name: no HTML, comment, image or non-web link,
// and nothing that notifies, references, closes or forges a marker. It refuses one over MaxSummaryBytes, as written or
// once made safe.
func CleanSummary(raw string) (string, error) {
	if len(raw) > MaxSummaryBytes {
		return "", fmt.Errorf("%w: it is %d bytes, over the cap of %d", ErrSummaryTooLong, len(raw), MaxSummaryBytes)
	}
	s := strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(raw, ""), "\r\n", "\n"), "\r", "\n")
	s = strings.Map(summaryPrintable, s)
	s = strings.TrimSpace(summaryUntilStable(s, summaryStripMarkup))
	s = summaryLink.ReplaceAllStringFunc(s, summaryKeepWebLink)
	s = summaryForged.ReplaceAllString(s, "moor&#58;$1")
	s = summaryClosing.ReplaceAllStringFunc(s, summaryBreakKeyword)
	s = strings.TrimSpace(summaryOnlyOutside(s, summaryNeutralise))
	if len(s) > MaxSummaryBytes {
		return "", fmt.Errorf("%w: it is %d bytes once made safe, over the cap of %d", ErrSummaryTooLong, len(s), MaxSummaryBytes)
	}
	return s, nil
}

func summaryPrintable(r rune) rune {
	switch {
	case r == '\n' || r == '\t':
		return r
	case r < 0x20 || (r >= 0x7f && r < 0xa0), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return -1
	}
	return r
}

// summaryStripMarkup turns a web autolink into its bare address first, since the tag pattern would take it.
func summaryStripMarkup(s string) string {
	s = summaryAutolink.ReplaceAllString(s, "$1")
	for _, re := range []*regexp.Regexp{summaryHTMLComment, summaryHTMLTag, summaryImage, summaryDefinition} {
		s = re.ReplaceAllString(s, "")
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "<!--", ""), "-->", "")
}

// summaryUntilStable repeats f, since taking one tag out can join the text around it into another.
func summaryUntilStable(s string, f func(string) string) string {
	for {
		next := f(s)
		if next == s {
			return s
		}
		s = next
	}
}

// summaryKeepWebLink keeps a web link or a fragment link and gives only the text of any other, or of an issue link.
func summaryKeepWebLink(m string) string {
	parts := summaryLink.FindStringSubmatch(m)
	text, dest := parts[1], parts[2]
	web := strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "http://")
	if summaryFragmentOK.MatchString(dest) || (web && !summaryIssueURL.MatchString(dest)) {
		return "[" + text + "](" + dest + ")"
	}
	return text
}

func summaryBreakKeyword(m string) string {
	p := summaryClosing.FindStringSubmatch(m)
	return p[1][:1] + summaryZeroWidth + p[1][1:] + p[2] + p[3]
}

func summaryOnlyOutside(s string, f func(string) string) string {
	var b strings.Builder
	last := 0
	for _, loc := range summaryProtected.FindAllStringIndex(s, -1) {
		b.WriteString(f(s[last:loc[0]]))
		b.WriteString(summaryGuardAddress(s[loc[0]:loc[1]]))
		last = loc[1]
	}
	b.WriteString(f(s[last:]))
	return b.String()
}

func summaryGuardAddress(span string) string {
	if strings.HasPrefix(span, "http") && summaryIssueURL.MatchString(span) && !strings.Contains(span, summaryZeroWidth) {
		return strings.Replace(span, "://", "://"+summaryZeroWidth, 1)
	}
	return span
}

func summaryNeutralise(s string) string {
	s = summaryReference.ReplaceAllString(s, "$1#"+summaryZeroWidth+"$2")
	return summaryMention.ReplaceAllString(s, "$1@"+summaryZeroWidth+"$2")
}

// AnchorSummary points each fragment link of the summary at that fragment of the result page.
func AnchorSummary(summary, pageURL string) string {
	if !strings.HasPrefix(pageURL, "https://") && !strings.HasPrefix(pageURL, "http://") {
		return summary
	}
	base, _, _ := strings.Cut(pageURL, "#")
	return summaryFragmentLink.ReplaceAllString(summary, "]("+strings.ReplaceAll(base, "$", "$$")+"#$1)")
}
