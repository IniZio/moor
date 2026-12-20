package slack_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
)

func TestAMessageEscapesItsLineAndFillsEachRowToTheHeader(t *testing.T) {
	a := domain.Announcement{
		Repo: domain.Repo{Host: "github.com", Path: "oursky/a<b"}, Spec: "sweep & co", URL: "https://moor.example/tasks/9",
		Header: []string{"Case", "Do", "Result"},
		Rows:   []domain.TableRow{{CaseRow: domain.CaseRow{Case: "x", Outcome: domain.OutcomeLook}, Cells: []string{"x", "Check"}}},
	}
	raw, err := json.Marshal(slack.Message("C1", a))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Channel, Text string
		Blocks        []struct {
			Type string
			Rows [][]struct{ Type, Text string }
		}
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if line := "*a&lt;b* · sweep &amp; co · 1 to check · <https://moor.example/tasks/9|Open in moor>"; got.Channel != "C1" || got.Text != line {
		t.Errorf("channel %q text %q, want C1 and %q", got.Channel, got.Text, line)
	}
	if len(got.Blocks) != 2 || got.Blocks[1].Type != "table" || len(got.Blocks[1].Rows) != 2 {
		t.Fatalf("blocks %+v, want a section and a table of the header and one row", got.Blocks)
	}
	var cells []string
	for _, c := range got.Blocks[1].Rows[1] {
		if c.Type != "raw_text" {
			t.Errorf("cell type %q, want raw_text", c.Type)
		}
		cells = append(cells, c.Text)
	}
	if want := []string{"x", "Check", ""}; !slices.Equal(cells, want) {
		t.Errorf("row %q, want %q", cells, want)
	}
}
