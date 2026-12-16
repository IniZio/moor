package web

import (
	"bytes"
	stdhtml "html"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/IniZio/moor/internal/domain"
)

// reportMarkdown draws a report as GitHub does: tables, strikethrough, task lists, bare links and ids on headings. Raw
// HTML passes through, since a report is served as a page under the sandbox that any published page runs in.
var reportMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID(), parser.WithASTTransformers(util.Prioritized(newTabLinks{keepFragments: true}, 100))),
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

// reportHTML is the markdown report drawn as a whole page with the report's one stylesheet, with the counts lines of its
// case tables. A report that does not convert is drawn as plain text.
func reportHTML(md []byte) []byte {
	md = []byte(domain.CountCases(string(md)))
	var body bytes.Buffer
	if err := reportMarkdown.Convert(md, &body); err != nil {
		body.Reset()
		body.WriteString("<pre>" + stdhtml.EscapeString(string(md)) + "</pre>")
	}
	var page bytes.Buffer
	page.WriteString("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>" + reportTitle(md) + "</title>" +
		"<style>" + reportStyle + "</style></head><body><main>\n")
	page.Write(body.Bytes())
	page.WriteString("</main></body></html>\n")
	return page.Bytes()
}

// reportTitle is the text of the report's first heading, or "Result".
func reportTitle(md []byte) string {
	doc := reportMarkdown.Parser().Parse(text.NewReader(md))
	title := "Result"
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering {
			if t := strings.TrimSpace(string(h.Lines().Value(md))); t != "" {
				title = t
			}
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return stdhtml.EscapeString(title)
}
