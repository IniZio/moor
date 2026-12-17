package web

import (
	"context"
	"log"
	"net/url"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"

	"github.com/IniZio/moor/internal/domain"
)

// raisedRow is a row of a report that a person must see: its case, the task's word for it, the note after the word, and,
// for a blocked row, the address of the report's section for it.
type raisedRow struct {
	Case, Word, Note, Href string
}

// raisedOf reads the look and blocked rows of the task's newest standing report, from the report text its version keeps,
// with their counts as one line. A task that cannot be read has none, and does not fail the page.
func (s *server) raisedOf(ctx context.Context, id domain.TaskID) (string, []raisedRow) {
	if s.deps.Tasks == nil || s.deps.Results == nil {
		return "", nil
	}
	versions, err := s.deps.Tasks.Versions(ctx, id)
	if err != nil {
		log.Printf("results of task %s in the inbox: %v", id, err)
		return "", nil
	}
	standing, ok := domain.StandingVersion(versions)
	if !ok {
		return "", nil
	}
	words, err := s.deps.Results.ResultWords(ctx, id)
	if err != nil {
		log.Printf("result words of task %s in the inbox: %v", id, err)
		return "", nil
	}
	all := domain.CaseRows(standing.Summary, words)
	page := "/results/" + url.PathEscape(string(id)) + "/" + strconv.Itoa(standing.N)
	var rows []raisedRow
	for _, r := range domain.RaisedRows(all) {
		row := raisedRow{Case: r.Case, Word: r.Result, Note: strings.Join(strings.Fields(r.Note), " ")}
		if r.Outcome == domain.OutcomeBlocked {
			row.Href = page + "#" + headingID(r.Case)
		}
		rows = append(rows, row)
	}
	return domain.RaisedCounts(all, words), rows
}

// headingID is the id the report page gives a heading that reads text.
func headingID(text string) string {
	return string(parser.NewContext().IDs().Generate([]byte(text), ast.KindHeading))
}
