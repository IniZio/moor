package github

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// TargetKind names what an answer to a pull request is: one comment on it.
const TargetKind = "github.pull_request_comment"

// Target says where the answer to a pull request event goes. An event that is not a pull request has none.
func (*Adapter) Target(ev domain.Event) (domain.DeliveryTarget, bool) {
	c, ok := prEventFrom(ev)
	if !ok || ev.Source != Source {
		return domain.DeliveryTarget{}, false
	}
	t := domain.DeliveryTarget{Kind: TargetKind, Ref: string(ev.Group), Label: "pull request #" + strconv.Itoa(c.PullRequest.Number)}
	if c.PullRequest.HTMLURL != "" {
		t.Link = c.PullRequest.HTMLURL + "#issuecomment-" + domain.AnswerIDMark
	}
	return t, true
}

// AnswerURL is the address of the comment an answer posted, which GitHub anchors on the pull request's page.
func (*Adapter) AnswerURL(ev domain.Event, d domain.DeliveredData) (string, bool) {
	c, ok := prEventFrom(ev)
	if !ok || ev.Source != Source || c.PullRequest.HTMLURL == "" || d.ExternalID == "" {
		return "", false
	}
	return c.PullRequest.HTMLURL + "#issuecomment-" + url.PathEscape(d.ExternalID), true
}

// marker is the hidden line that opens the comment, so the product can find it again when it has lost its id.
func marker(t domain.DeliveryTarget) string { return "<!-- moor:answer " + t.Ref + " -->" }

func sectionMarker(spec domain.SpecName, s domain.Section) string {
	return "<!-- moor:section spec=" + url.QueryEscape(string(spec)) + " rev=" + url.QueryEscape(string(s.Rev)) + " -->"
}

// Body is the comment: one section per task spec, each opened by a hidden marker that carries the spec and the
// head commit. A section is the task's report alone, or the task's one line when it has no report.
func (*Adapter) Body(d domain.Delivery) string {
	specs := make([]domain.SpecName, 0, len(d.Sections))
	for spec := range d.Sections {
		specs = append(specs, spec)
	}
	slices.Sort(specs)
	opening := marker(domain.DeliveryTarget{Ref: d.Ref}) + "\n"
	parts := make([]*sectionText, 0, len(specs))
	for _, spec := range specs {
		parts = append(parts, textOf(spec, d.Sections[spec]))
	}
	fitComment(opening, parts)
	var b strings.Builder
	b.WriteString(opening)
	for _, p := range parts {
		b.WriteString(p.String())
	}
	return b.String()
}

// sectionText is one section of the comment: the lines that open it, its report and the line that closes it. Only the
// report can be cut. rev is the build the closing line names when the report does not, or empty.
type sectionText struct {
	head, text, link, watch string
	rev                     domain.Revision
	cut                     bool
}

func (p *sectionText) String() string {
	if p.text == "" {
		return p.head
	}
	s := p.head + "\n" + p.text + "\n"
	if last := p.last(); last != "" {
		s += "\n" + last
	}
	return s
}

// last is the line under the report, with the build and the result page when the report leaves them out.
func (p *sectionText) last() string {
	var parts []string
	if p.rev != "" && !namesBuild(p.text, p.rev) {
		parts = append(parts, buildText(p.rev))
	}
	if p.link != "" && !strings.Contains(p.text, "]("+p.link+")") {
		parts = append(parts, "[Result page]("+p.link+")")
	}
	if p.watch != "" {
		parts = append(parts, "[Watch]("+p.watch+")")
	}
	if len(parts) == 0 {
		return ""
	}
	return "<sub>" + strings.Join(parts, " · ") + "</sub>\n"
}

func buildText(r domain.Revision) string { return "Build `" + shortRev(r) + "`" }

var (
	address  = regexp.MustCompile(`\]\([^)\s]*\)|https?://[^\s<>()\]]+`)
	buildish = regexp.MustCompile(`\b[0-9a-f]{7,}\b`)
)

// namesBuild says the report shows the commit to its reader, so one inside an address does not count.
func namesBuild(report string, rev domain.Revision) bool {
	return slices.ContainsFunc(buildish.FindAllString(address.ReplaceAllString(report, "]"), -1), func(s string) bool {
		return strings.HasPrefix(string(rev), s)
	})
}

func textOf(spec domain.SpecName, s domain.Section) *sectionText {
	p := &sectionText{head: "\n" + sectionMarker(spec, s) + "\n", rev: s.Rev}
	if last := s.Last; last != nil {
		p.head += failedLine(spec, s)
		if run := webURL(s.RunURL); run != "" {
			p.head += " · [Run page](" + run + ")"
		}
		p.head += " · the report below is from `" + shortRev(last.Rev) + "`\n"
		s, p.rev = *last, ""
		if s.Summary == "" {
			p.head += "\n"
		}
	}
	p.link, p.watch = webURL(s.URL), webURL(s.Watch)
	if s.Summary == "" {
		p.head += lineAlone(spec, s)
		return p
	}
	text := domain.ShowSummaryFileLinks(s.Summary, func(path string) string { return fileURL(p.link, path) })
	p.text = showPictures(domain.AnchorSummary(text, p.link), s.Pictures, p.link)
	return p
}

func failedLine(spec domain.SpecName, s domain.Section) string {
	return fmt.Sprintf("**%s** at `%s` failed: %s", spec, shortRev(s.Rev), oneLine(s.Failure))
}

func lineAlone(spec domain.SpecName, s domain.Section) string {
	line := failedLine(spec, s)
	if s.Failure == "" {
		line = fmt.Sprintf("**%s** at `%s`: %s", spec, shortRev(s.Rev), oneLine(s.Line))
	}
	line += "\n"
	if link := webURL(s.URL); link != "" {
		line += "[Result page](" + link + ")\n"
	}
	if watch := webURL(s.Watch); watch != "" {
		line += "[Watch](" + watch + ")\n"
	}
	if run := webURL(s.RunURL); s.Failure != "" && run != "" {
		line += "[Run page](" + run + ")\n"
	}
	return line
}

// maxComment is how long the comment may be: GitHub refuses one of 65536 characters, and this leaves room for what
// the cut sections add.
const maxComment = 65000

// fitComment cuts the longest summary of the sections, until the comment opened by opening is within maxComment.
func fitComment(opening string, parts []*sectionText) {
	for {
		over, longest := utf8.RuneCountInString(opening)-maxComment, longestUncut(parts)
		for _, p := range parts {
			over += utf8.RuneCountInString(p.String())
		}
		if over <= 0 || longest == nil {
			return
		}
		longest.cutBy(over)
	}
}

// longestUncut is the section with the longest summary that is not yet cut, or nil.
func longestUncut(parts []*sectionText) *sectionText {
	var longest *sectionText
	for _, p := range parts {
		if !p.cut && (longest == nil || len(p.text) > len(longest.text)) {
			longest = p
		}
	}
	return longest
}

// cutBy cuts at least over characters off the summary with domain.CutReport, the cut a report's kept text had at
// publish, so the summary ends with one line that links the whole report however often it is cut.
func (p *sectionText) cutBy(over int) {
	if p.rev != "" {
		// The cut can take the build's name out of the report, and the line under it then names the build.
		over += utf8.RuneCountInString("\n<sub>" + buildText(p.rev) + " · </sub>\n")
	}
	p.text, p.cut = domain.CutReport(p.text, utf8.RuneCountInString(p.text)-over, p.link), true
}

// pictureWidth is the width a picture shows at in the comment, so a run of screenshots stays a list to scan.
const pictureWidth = 400

// showPictures draws each picture of the summary from the address shown names for it, as an image of a set width,
// which renders in a table cell and a fold too. One with no address is a link to its file, or its text alone when there
// is no page.
func showPictures(summary string, shown map[string]string, page string) string {
	return domain.ShowSummaryPictures(summary, func(p domain.SummaryPicture) string {
		alt := cmp.Or(p.Alt, path.Base(p.Path))
		if src := webURL(shown[p.Path]); src != "" {
			return fmt.Sprintf(`<img src="%s" alt="%s" width="%d">`, html.EscapeString(src), html.EscapeString(alt), pictureWidth)
		}
		if file := fileURL(page, p.Path); file != "" {
			return "[" + alt + "](" + file + ")"
		}
		return alt
	})
}

// fileURL is the address of one file of the result page, or empty when there is no page.
func fileURL(page, file string) string {
	if page == "" {
		return ""
	}
	return page + "/files/" + (&url.URL{Path: file}).EscapedPath()
}

func shortRev(r domain.Revision) string {
	if len(r) > 7 {
		return string(r[:7])
	}
	return string(r)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// webURL keeps an address the agent chose only when it is a web address, since the comment links it.
func webURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

// place splits a target's ref, owner/name#number, into its parts.
func place(t domain.DeliveryTarget) (owner, name string, number int, err error) {
	path, n, found := strings.Cut(t.Ref, "#")
	owner, name, ok := strings.Cut(path, "/")
	number, convErr := strconv.Atoi(n)
	if !found || !ok || convErr != nil {
		return "", "", 0, fmt.Errorf("%q is not owner/name#number", t.Ref)
	}
	return owner, name, number, nil
}

// withMarker finds the comment that opens with the marker of the place.
func withMarker(comments []*github.IssueComment, t domain.DeliveryTarget) (string, bool) {
	i := slices.IndexFunc(comments, func(c *github.IssueComment) bool { return strings.HasPrefix(c.GetBody(), marker(t)) })
	if i < 0 {
		return "", false
	}
	return strconv.FormatInt(comments[i].GetID(), 10), true
}

// Find looks for the comment the product made on the pull request before, by its marker.
func (a *Adapter) Find(ctx context.Context, t domain.DeliveryTarget) (string, bool, error) {
	owner, name, number, err := place(t)
	if err != nil {
		return "", false, err
	}
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return "", false, sourceError(ctx, err)
	}
	opts := &github.IssueListCommentsOptions{ListOptions: github.ListOptions{PerPage: 100}}
	for {
		comments, resp, err := c.Issues.ListComments(ctx, owner, name, number, opts)
		if err != nil {
			return "", false, fmt.Errorf("list comments of %s: %w", t.Ref, sourceError(ctx, err))
		}
		if id, ok := withMarker(comments, t); ok {
			return id, true, nil
		}
		if resp.NextPage == 0 {
			return "", false, nil
		}
		opts.Page = resp.NextPage
	}
}

// Post makes the comment and returns its id.
func (a *Adapter) Post(ctx context.Context, t domain.DeliveryTarget, body string) (string, error) {
	owner, name, number, err := place(t)
	if err != nil {
		return "", err
	}
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return "", sourceError(ctx, err)
	}
	made, _, err := c.Issues.CreateComment(ctx, owner, name, number, &github.IssueComment{Body: &body})
	if err != nil {
		return "", fmt.Errorf("comment on %s: %w", t.Ref, sourceError(ctx, err))
	}
	return strconv.FormatInt(made.GetID(), 10), nil
}

// Edit replaces the body of the comment Post made.
func (a *Adapter) Edit(ctx context.Context, t domain.DeliveryTarget, externalID, body string) error {
	owner, name, _, err := place(t)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(externalID, 10, 64)
	if err != nil {
		return fmt.Errorf("comment id %q: %w", externalID, err)
	}
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return sourceError(ctx, err)
	}
	if _, _, err := c.Issues.EditComment(ctx, owner, name, id, &github.IssueComment{Body: &body}); err != nil {
		return fmt.Errorf("edit comment %d on %s: %w", id, t.Ref, sourceError(ctx, err))
	}
	return nil
}
