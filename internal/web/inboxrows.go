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

// raisedOf reads the look and blocked rows of the task's newest standing result, from the table its spec says holds them,
// for the one item the detail draws. A task that cannot be read has none, and does not fail the page.
func (s *server) raisedOf(ctx context.Context, id domain.TaskID) []raisedRow {
	if s.deps.Tasks == nil {
		return nil
	}
	versions, err := s.deps.Tasks.Versions(ctx, id)
	if err != nil {
		log.Printf("results of task %s in the inbox: %v", id, err)
		return nil
	}
	standing, ok := domain.StandingVersion(versions)
	if !ok {
		return nil
	}
	t, err := s.deps.Tasks.Load(ctx, id)
	if err != nil {
		log.Printf("task %s in the inbox: %v", id, err)
		return nil
	}
	spec, err := s.specOfRun(ctx, t)
	if err != nil {
		log.Printf("saved task of task %s in the inbox: %v", id, err)
		return nil
	}
	table, _ := spec.StandingCases(versions)

	page := "/results/" + url.PathEscape(string(id)) + "/" + strconv.Itoa(standing.N)
	var rows []raisedRow
	for _, r := range domain.RaisedRows(table.CaseRows()) {
		row := raisedRow{Case: r.Case, Word: r.Result, Note: strings.Join(strings.Fields(r.Note), " ")}
		if r.Outcome == domain.OutcomeBlocked {
			row.Href = page + "#" + headingID(r.Case)
		}
		rows = append(rows, row)
	}
	return rows
}

// headingID is the id the report page gives a heading that reads text.
func headingID(text string) string {
	return string(parser.NewContext().IDs().Generate([]byte(text), ast.KindHeading))
}

// outputsOfEnded lists the ended tasks of the waiting items in one read, the one the Tasks list makes for its rows, so
// no card reads its own. A failed read leaves the cards without chips and does not fail the page.
func (s *server) outputsOfEnded(ctx context.Context, box domain.Inbox) map[domain.TaskID]domain.TaskListing {
	var ids []domain.TaskID
	for _, it := range box.Waiting {
		if it.Ended() {
			ids = append(ids, it.Task.ID)
		}
	}
	if len(ids) == 0 || s.deps.Tasks == nil {
		return nil
	}
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{IDs: ids, Sight: sightOf(ctx), Limit: len(ids)})
	if err != nil {
		log.Printf("outputs of the ended tasks in the inbox: %v", err)
		return nil
	}
	made := make(map[domain.TaskID]domain.TaskListing, len(list.Items))
	for _, l := range list.Items {
		made[l.Task.ID] = l
	}
	return made
}
