package web

import (
	"bytes"
	"cmp"
	"html"
	"path"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/IniZio/moor/internal/domain"
)

// summaryMarkdown leaves raw HTML out and drops script links, which goldmark does unless told not to.
var summaryMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.Table),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(newTabLinks{}, 100))),
)

// newTabLinks opens each link of a summary in a new tab, so the Run page stays where it is. A report keeps the links
// to its own headings, which scroll its page.
type newTabLinks struct{ keepFragments bool }

func (t newTabLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch l := n.(type) {
		case *ast.Link:
			if t.opensInNewTab(l) {
				blank(n)
			}
		case *ast.AutoLink:
			blank(n)
		}
		return ast.WalkContinue, nil
	})
}

func blank(n ast.Node) {
	n.SetAttributeString("target", []byte("_blank"))
	n.SetAttributeString("rel", []byte("noopener noreferrer"))
}

func (t newTabLinks) opensInNewTab(l *ast.Link) bool {
	return !t.keepFragments || !bytes.HasPrefix(l.Destination, []byte("#"))
}

// summaryHTML draws a result's summary as HTML, with its fragment links pointing at the result page. The page draws no
// fold, so each fold tag becomes a paragraph break and the summary line stays as text. Each picture shows from the
// version's own files at the address file gives it, or is a link to the result page when the version has none.
func summaryHTML(md, pageURL string, file func(path string) string) string {
	if md == "" {
		return ""
	}
	md = domain.ShowSummaryFileLinks(md, func(p string) string {
		if file != nil {
			return file(p)
		}
		return pageURL
	})
	md = domain.ShowSummaryPictures(domain.AnchorSummary(md, pageURL), func(p domain.SummaryPicture) string {
		alt := cmp.Or(p.Alt, path.Base(p.Path))
		switch {
		case file != nil:
			return "![" + alt + "](<" + file(p.Path) + ">)"
		case pageURL != "":
			return "[" + alt + "](" + pageURL + ")"
		}
		return alt
	})
	var out bytes.Buffer
	if err := summaryMarkdown.Convert([]byte(domain.UnfoldSummary(md)), &out); err != nil {
		return "<p>" + html.EscapeString(md) + "</p>"
	}
	return out.String()
}
