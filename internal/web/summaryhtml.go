package web

import (
	"bytes"
	"html"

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

// newTabLinks opens each link of a summary in a new tab, so the Run page stays where it is.
type newTabLinks struct{}

func (newTabLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if _, ok := n.(*ast.Link); ok && entering {
			n.SetAttributeString("target", []byte("_blank"))
			n.SetAttributeString("rel", []byte("noopener noreferrer"))
		}
		return ast.WalkContinue, nil
	})
}

// summaryHTML draws a result's summary as HTML, with its fragment links pointing at the result page. The page draws no
// fold, so each fold tag becomes a paragraph break and the summary line stays as text.
func summaryHTML(md, pageURL string) string {
	if md == "" {
		return ""
	}
	var out bytes.Buffer
	if err := summaryMarkdown.Convert([]byte(domain.UnfoldSummary(domain.AnchorSummary(md, pageURL))), &out); err != nil {
		return "<p>" + html.EscapeString(md) + "</p>"
	}
	return out.String()
}
