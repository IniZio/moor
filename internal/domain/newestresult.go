package domain

import "encoding/json"

// ResultGist is what a list shows of a task's newest result page without reading the page: its line, how its case rows
// came out in the task's words, and the worst outcome among them. Each is empty when the page has none.
type ResultGist struct {
	Line, Counts string
	Worst        Outcome
}

// NewestResult is the gist of the last result page a task published, read from its rows, and empty when it published none.
func NewestResult(rows []EventRow) ResultGist {
	var g ResultGist
	for _, r := range rows {
		var d PublishedData
		if r.Kind == KindPublished && json.Unmarshal(r.Data, &d) == nil && d.Version > 0 {
			g = ResultGist{Line: d.Line, Counts: d.Counts, Worst: d.Worst}
		}
	}
	return g
}
