package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxSummaryBytes caps a summary, as the agent wrote it and again once it is made safe. A markdown report that is its
// own summary has no cap here: it is the page, and the text kept of it is cut to MaxKeptReportChars with CutReport.
const MaxSummaryBytes = 6000

// MaxKeptReportChars is how much of a markdown report the portal keeps as its text, in the version, the published
// event and the delivery: the report cut with CutReport at publish. A comment of one section holds that much with its
// heading and links inside GitHub's limit, so a report cut here is not cut again by a comment of one section. The
// page itself is kept whole.
const MaxKeptReportChars = 60000

// ErrSummaryTooLong is the reason a summary is refused.
var ErrSummaryTooLong = errors.New("the summary is too long")

// ErrNoContentsWrite is a store of an answer's pictures that GitHub refused: the App may not write the repository's
// contents.
var ErrNoContentsWrite = errors.New("the GitHub App needs contents: write")

// ErrSummaryFolds is the reason a summary or a report is refused when its details and summary tags do not balance or
// nest. It is said of the report in a report's own words.
var ErrSummaryFolds = errors.New("the summary's folds are broken")

// foldError is ErrSummaryFolds with the problem, said of subject: a summary or a report.
type foldError struct{ subject, problem string }

func (e foldError) Error() string        { return "the " + e.subject + "'s folds are broken: " + e.problem }
func (e foldError) Is(target error) bool { return target == ErrSummaryFolds }

// summaryZeroWidth, U+200B, breaks what a platform would turn into a mention, reference or closing keyword.
const summaryZeroWidth = "\xe2\x80\x8b"

var (
	summaryHTMLComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	summaryHTMLTag      = regexp.MustCompile(`</?[A-Za-z][^>]*>|<[!?][^>]*>`)
	summaryFoldTag      = regexp.MustCompile(`</?(?:details|summary)>`)
	summaryBreakTag     = regexp.MustCompile(`<br ?/?>`)
	summaryAutolink     = regexp.MustCompile(`<(https?://[^>\s]+)>`)
	summaryImage        = regexp.MustCompile(`!\[[^\]]*\](?:\([^)]*\)|\[[^\]]*\])`)
	summaryDefinition   = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:.*$`)
	summaryLink         = regexp.MustCompile(`(!?)\[([^\]]*)\]\(\s*<?([^)\s>]*)>?(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	summaryPicture      = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]*)\)`)
	summaryForged       = regexp.MustCompile(`(?i)moor:(answer|section)`)
	summaryClosing      = regexp.MustCompile(`(?i)\b(close[sd]?|fix(?:e[sd])?|resolve[sd]?)(\s*:?\s*)(#\d|https?://\S*/(?:issues|pull)/\d|[\w.-]+/[\w.-]+#\d)`)
	summaryIssueURL     = regexp.MustCompile(`^https?://\S*/(?:issues|pull)/\d`)
	summaryReference    = regexp.MustCompile(`(^|[^&])#(\d)`)
	summaryMention      = regexp.MustCompile(`(^|\W)@([A-Za-z0-9_])`)
	summaryProtected    = regexp.MustCompile(`\]\([^)\s]*\)|https?://[^\s<>()\]]+`)
	summaryFragmentLink = regexp.MustCompile(`\]\(#([^)\s]*)\)`)
	summaryFragmentOK   = regexp.MustCompile(`^#[A-Za-z0-9._~%:/-]*$`)
)

// WritesMention tells whether text writes an @ that a platform would read as a mention of a login: the rule CleanSummary
// breaks.
func WritesMention(text string) bool { return summaryMention.MatchString(text) }

// CleanSummary makes the agent's summary safe to post under the product's name: no HTML but the four fold tags and the
// line break, no comment, image or non-web link, and nothing that notifies, references, closes or forges a marker. It
// refuses one over MaxSummaryBytes, as written or once made safe, and one whose fold tags do not balance.
func CleanSummary(raw string) (string, error) { return cleanSummary(raw, MaxSummaryBytes, "summary") }

// CleanReport is CleanSummary for a markdown report that is its own summary, of any size and refused in the words of a
// report. It is cleaned whole, so its folds and rows are judged as written; the cut to a comment's size is CutSummary's.
func CleanReport(raw string) (string, error) { return cleanSummary(raw, 0, "report") }

// cleanSummary cleans raw, which may not pass limit bytes unless limit is 0. subject names it in a refusal.
func cleanSummary(raw string, limit int, subject string) (string, error) {
	if limit > 0 && len(raw) > limit {
		return "", fmt.Errorf("%w: it is %d bytes, over the cap of %d", ErrSummaryTooLong, len(raw), limit)
	}
	s := strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(raw, ""), "\r\n", "\n"), "\r", "\n")
	s = strings.Map(summaryPrintable, s)
	s = strings.TrimSpace(summaryUntilStable(s, summaryStripMarkup))
	s = summaryLink.ReplaceAllStringFunc(s, summaryKeepWebLink)
	s = summaryForged.ReplaceAllString(s, "moor&#58;$1")
	s = summaryClosing.ReplaceAllStringFunc(s, summaryBreakKeyword)
	s = strings.TrimSpace(summaryOnlyOutside(s, summaryNeutralise))
	if limit > 0 && len(s) > limit {
		return "", fmt.Errorf("%w: it is %d bytes once made safe, over the cap of %d", ErrSummaryTooLong, len(s), limit)
	}
	if err := summaryCheckFolds(s, subject); err != nil {
		return "", err
	}
	return s, nil
}

// UnfoldSummary turns the four fold tags into paragraph breaks and each line break into a space, for a reader that
// cannot draw them: a Markdown renderer that drops raw HTML would drop the text of a tag's line with it.
func UnfoldSummary(s string) string {
	return summaryBreakTag.ReplaceAllString(summaryFoldTag.ReplaceAllString(s, "\n\n"), " ")
}

// CutSummary is the lines of a cleaned summary that end within its first n characters and leave every fold closed: a
// cut that would leave a details open ends before that fold instead. A comment is where a report is cut, since
// GitHub bounds one and the report is the page without a bound; a cut at a line keeps a table row or a picture whole.
func CutSummary(s string, n int) string {
	runes := []rune(s)
	if n <= 0 {
		return ""
	}
	if n >= len(runes) {
		return s
	}
	head := string(runes[:n+1])
	depth, keep, at := 0, 0, 0
	for _, line := range strings.SplitAfter(head, "\n") {
		if !strings.HasSuffix(line, "\n") {
			break
		}
		at += len(line)
		depth += foldDepthChange(line)
		if depth == 0 {
			keep = at - 1
		}
	}
	return head[:keep]
}

// reportCutLead opens the line that ends a cut report.
const reportCutLead = "The rest of this report is left out of the comment"

// CutReport is a cleaned report in at most n characters: the lines CutSummary keeps, then one line that says the rest
// is left out and links the whole report at link, when there is one. A report that fits is given as it is. A report
// already cut ends with that line once when it is cut again, and one whose first line alone does not fit is that line.
func CutReport(report string, n int, link string) string {
	if utf8.RuneCountInString(report) <= n {
		return report
	}
	notice := reportCutLead + "."
	if link != "" {
		notice = reportCutLead + ": [read the full report](" + link + ")."
	}
	body := report
	if i := strings.LastIndex(report, "\n\n"+reportCutLead); i >= 0 && !strings.Contains(report[i+2:], "\n") {
		body = report[:i]
	}
	kept := strings.TrimRight(CutSummary(body, n-utf8.RuneCountInString(notice)-2), "\n")
	if kept == "" {
		return notice
	}
	return kept + "\n\n" + notice
}

// foldDepthChange is how many more folds line opens than it closes.
func foldDepthChange(line string) int {
	change := 0
	for _, tag := range summaryFoldTag.FindAllString(line, -1) {
		if tag[1] == '/' {
			change--
		} else {
			change++
		}
	}
	return change
}

// summaryCheckFolds says how the fold tags that survived cleaning fail to balance or nest, or gives nil. A details
// holds a summary and text, a summary holds text only, and a summary sits directly in a details.
func summaryCheckFolds(s, subject string) error {
	var open []string
	for _, tag := range summaryFoldTag.FindAllString(s, -1) {
		top := ""
		if len(open) > 0 {
			top = open[len(open)-1]
		}
		if problem := summaryFoldProblem(tag, top); problem != "" {
			return foldError{subject, problem}
		}
		if tag[1] == '/' {
			open = open[:len(open)-1]
		} else {
			open = append(open, strings.Trim(tag, "<>"))
		}
	}
	if len(open) > 0 {
		return foldError{subject, "<" + open[len(open)-1] + "> is never closed"}
	}
	return nil
}

// summaryFoldProblem says why tag may not follow an open element named top, or gives "".
func summaryFoldProblem(tag, top string) string {
	switch {
	case tag == "<details>" && top == "summary":
		return "<details> may not sit in a <summary>"
	case tag == "<summary>" && top != "details":
		return "<summary> must sit directly in a <details>"
	case tag == "</summary>" && top != "summary":
		return "</summary> has no <summary> before it"
	case tag == "</details>" && top == "summary":
		return "</details> while a <summary> is still open"
	case tag == "</details>" && top != "details":
		return "</details> has no <details> before it"
	}
	return ""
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

// summaryStripMarkup turns a web autolink into its bare address first, since the tag pattern would take it. Only a tag
// that is exactly a fold string or a line break stays, so an attribute, a letter case or an enclosing tag strips it.
func summaryStripMarkup(s string) string {
	s = summaryAutolink.ReplaceAllString(s, "$1")
	s = summaryHTMLComment.ReplaceAllString(s, "")
	s = summaryHTMLTag.ReplaceAllStringFunc(s, func(tag string) string {
		if summaryFoldTag.MatchString(tag) && len(summaryFoldTag.FindString(tag)) == len(tag) {
			return tag
		}
		if summaryBreakTag.FindString(tag) == tag {
			return "<br>"
		}
		return ""
	})
	s = summaryImage.ReplaceAllStringFunc(s, func(img string) string {
		if p, ok := summaryPictureOf(img); ok {
			return "![" + p.Alt + "](" + p.Path + ")"
		}
		return ""
	})
	s = summaryDefinition.ReplaceAllString(s, "")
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

// summaryKeepWebLink keeps a picture, a web link or a fragment link and gives only the text of any other, or of an
// issue link.
func summaryKeepWebLink(m string) string {
	parts := summaryLink.FindStringSubmatch(m)
	if p, ok := summaryPictureOf(m); ok {
		return "![" + p.Alt + "](" + p.Path + ")"
	}
	text, dest := parts[2], parts[3]
	web := strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "http://")
	if summaryFragmentOK.MatchString(dest) || summaryFileOK(dest) || (web && !summaryIssueURL.MatchString(dest)) {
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

// summaryFileOK says dest is a plain relative path to a file of the result's folder: no scheme, no way out of the folder.
func summaryFileOK(dest string) bool {
	return fs.ValidPath(dest) && dest != "." && len(dest) <= MaxResultPathBytes && !strings.ContainsAny(dest, ":?#%\\<>\"'&")
}

// ShowSummaryFileLinks puts the address to(path) in each link of a cleaned summary that names a file of the result's
// folder, and leaves only the text of one that gets no address.
func ShowSummaryFileLinks(summary string, to func(path string) string) string {
	return summaryLink.ReplaceAllStringFunc(summary, func(m string) string {
		parts := summaryLink.FindStringSubmatch(m)
		if parts[1] != "" || !summaryFileOK(parts[3]) {
			return m
		}
		if addr := to(parts[3]); addr != "" {
			return "[" + parts[2] + "](" + addr + ")"
		}
		return parts[2]
	})
}

// AnchorSummary points each fragment link of the summary at that fragment of the result page.
func AnchorSummary(summary, pageURL string) string {
	if !strings.HasPrefix(pageURL, "https://") && !strings.HasPrefix(pageURL, "http://") {
		return summary
	}
	base, _, _ := strings.Cut(pageURL, "#")
	return summaryFragmentLink.ReplaceAllString(summary, "]("+strings.ReplaceAll(base, "$", "$$")+"#$1)")
}

// The caps on the pictures one section of an answer shows: how many, the bytes of each and the bytes of all. A
// picture past a cap shows as a link to the result page.
const (
	MaxShownPictures      = 30
	MaxShownPictureBytes  = 5 << 20
	MaxShownPicturesBytes = 20 << 20
)

// summaryPictureTypes are the extensions of the pictures a summary may show; a vector drawing is not one, since it can
// carry script.
var summaryPictureTypes = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}

// SummaryPicture is a picture a summary shows from one of its result's own files, written ![Alt](Path) with Path
// relative to the result's folder.
type SummaryPicture struct{ Alt, Path string }

// PictureFile is the content of one picture a summary shows, at its path in the result.
type PictureFile struct {
	Path string
	Body []byte
}

// summaryPictureOf reads img as a picture: an image whose destination is a plain relative path of a picture file, with
// no scheme, no escape out of the result's folder and no title.
func summaryPictureOf(img string) (SummaryPicture, bool) {
	m := summaryPicture.FindStringSubmatch(img)
	if m == nil || len(m[0]) != len(img) {
		return SummaryPicture{}, false
	}
	p := m[2]
	ok := fs.ValidPath(p) && p != "." && len(p) <= MaxResultPathBytes && !strings.ContainsAny(p, ":?#%\\<>\"'&") &&
		slices.Contains(summaryPictureTypes, strings.ToLower(path.Ext(p)))
	return SummaryPicture{Alt: m[1], Path: p}, ok
}

// SummaryPictures lists the pictures of a cleaned summary in the order they show, each path once.
func SummaryPictures(summary string) []SummaryPicture {
	var out []SummaryPicture
	for _, img := range summaryPicture.FindAllString(summary, -1) {
		p, ok := summaryPictureOf(img)
		if ok && !slices.ContainsFunc(out, func(o SummaryPicture) bool { return o.Path == p.Path }) {
			out = append(out, p)
		}
	}
	return out
}

// ShowSummaryPictures puts what show gives for each picture of a cleaned summary in its place.
func ShowSummaryPictures(summary string, show func(SummaryPicture) string) string {
	return summaryPicture.ReplaceAllStringFunc(summary, func(img string) string {
		if p, ok := summaryPictureOf(img); ok {
			return show(p)
		}
		return img
	})
}

// PicturesToShow picks the files of m that the summary shows as pictures, in its order, while they stay under the
// caps. A picture m does not hold as an image is left out.
func PicturesToShow(summary string, m ResultManifest) []ResultFile {
	var out []ResultFile
	var total int64
	for _, p := range SummaryPictures(summary) {
		f, ok := m.File(p.Path)
		kind, _, err := mime.ParseMediaType(f.ContentType)
		if !ok || err != nil || !strings.HasPrefix(kind, "image/") || f.Size > MaxShownPictureBytes || total+f.Size > MaxShownPicturesBytes {
			continue
		}
		out = append(out, f)
		total += f.Size
		if len(out) == MaxShownPictures {
			break
		}
	}
	return out
}
