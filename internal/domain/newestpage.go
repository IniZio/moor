package domain

import "encoding/json"

// NewestPublished is the last result page a task published, read from its rows, with a zero Version when it
// published none.
func NewestPublished(rows []EventRow) PublishedData {
	var page PublishedData
	for _, r := range rows {
		var d PublishedData
		if r.Kind == KindPublished && json.Unmarshal(r.Data, &d) == nil && d.Version > 0 {
			page = d
		}
	}
	return page
}
