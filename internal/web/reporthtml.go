package web

import (
	"bytes"
	"context"
	stdhtml "html"
	"io"
	"net/http"
	"path"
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

// servePage serves f, a file of version n among the files m, as a page: a markdown report drawn, an HTML page as it
// is, each with the addresses of the task's files it names signed. It gives false for any other file, and for a page
// larger than the portal draws, which the caller serves as it is.
func (s *server) servePage(w http.ResponseWriter, r *http.Request, id domain.TaskID, n int, m domain.ResultManifest, f domain.ResultFile) bool {
	markdown := domain.IsMarkdown(f.Path)
	if !markdown && !f.IsHTML() || f.Size > maxReportDraw {
		return false
	}
	body, err := s.deps.Results.Read(r.Context(), id, f, domain.BlobRange{})
	if !pageError(w, r, err) {
		return true
	}
	defer func() { _ = body.Close() }()
	page, err := io.ReadAll(io.LimitReader(body, maxReportDraw+1))
	if err != nil {
		serverError(w, r, err)
		return true
	}
	if markdown {
		words, err := s.deps.Results.ResultWords(r.Context(), id)
		if err != nil {
			serverError(w, r, err)
			return true
		}
		page = reportHTML(page, words)
	}
	page = signRefs(page, n, f.Path, m, func(v int, p string) string { return s.signedFile(id, v, p) })
	writePage(w, page, filesSandbox(s.public, taskFiles(id)))
	return true
}

// serveDrawn serves version n as its report drawn, with a link to its entry, when the report is the page but the entry
// is no page, as the table moor drew from a table's data is. It gives false for any other version.
func (s *server) serveDrawn(w http.ResponseWriter, r *http.Request, id domain.TaskID, n int, page domain.ResultPage, entry domain.ResultFile) bool {
	if page.Report == "" || domain.IsMarkdown(entry.Path) || entry.IsHTML() {
		return false
	}
	words, err := s.deps.Results.ResultWords(r.Context(), id)
	if err != nil {
		serverError(w, r, err)
		return true
	}
	name := path.Base(entry.Path)
	link := "<p>Drawn from <a href=\"" + stdhtml.EscapeString(escapePath(name)) + "\" target=\"_blank\" rel=\"noopener\">" + stdhtml.EscapeString(name) + "</a>.</p>\n"
	drawn := reportHTML([]byte(page.Report+"\n\n"+link), words)
	drawn = signRefs(drawn, n, entry.Path, *page.Manifest, func(v int, p string) string { return s.signedFile(id, v, p) })
	writePage(w, drawn, filesSandbox(s.public, taskFiles(id)))
	return true
}

// writePage answers with page as HTML under policy. Its signed addresses last an hour past the hour it is cached for.
func writePage(w http.ResponseWriter, page []byte, policy string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, max-age=3600")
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
