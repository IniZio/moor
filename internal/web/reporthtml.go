package web

import (
	"bytes"
	"context"
	stdhtml "html"
	"io"
	"net/http"
	"strconv"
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
// case tables in the task's words. A report that does not convert is drawn as plain text.
func reportHTML(md []byte, words domain.ResultWords) []byte {
	md = []byte(domain.CountCases(string(md), words))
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

// serveReport draws the markdown file f as a page, under the policy the version's files are served with, so the
// pictures it names by a relative path load from the same prefix.
func (s *server) serveReport(w http.ResponseWriter, r *http.Request, id domain.TaskID, f domain.ResultFile, policy string) {
	body, err := s.deps.Results.Read(r.Context(), id, f, domain.BlobRange{})
	if !pageError(w, r, err) {
		return
	}
	defer func() { _ = body.Close() }()
	md, err := io.ReadAll(io.LimitReader(body, maxReportDraw+1))
	if err != nil {
		serverError(w, r, err)
		return
	}
	words, err := s.deps.Results.ResultWords(r.Context(), id)
	if err != nil {
		serverError(w, r, err)
		return
	}
	page := reportHTML(md, words)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("ETag", `"`+f.Sum.String()+`-page"`)
	h.Set("Content-Length", strconv.Itoa(len(page)))
	_, _ = w.Write(page)
}

// reportWords are the result words a markdown report's counts are drawn in; any other result draws none.
func (s *server) reportWords(ctx context.Context, id domain.TaskID, in ResultInput) (domain.ResultWords, error) {
	if !in.Markdown {
		return nil, nil
	}
	return s.deps.Results.ResultWords(ctx, id) //nolint:wrapcheck // resultError branches on the store's own errors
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
