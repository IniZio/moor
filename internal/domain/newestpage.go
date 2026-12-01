package domain

import "encoding/json"

// NewestPage is the version of the last result page a task published, read from its rows, and zero when it
// published none.
func NewestPage(rows []EventRow) int {
	page := 0
	for _, r := range rows {
		var d PublishedData
		if r.Kind == KindPublished && json.Unmarshal(r.Data, &d) == nil && d.Version > 0 {
			page = d.Version
		}
	}
	return page
}
