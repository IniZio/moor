package domain

import (
	"cmp"
	"encoding/json"
	"strconv"
)

// OutputName is the output published, which a row from before a task had several leaves out.
func (d PublishedData) OutputName() string { return cmp.Or(d.Output, ResultOutput) }

// Name is the version a person reads, such as "v2".
func (d PublishedData) Name() string { return "v" + strconv.Itoa(cmp.Or(d.Rev, d.Version)) }

// NewestPublished is the last version of its main output a task published, read from its rows, with a zero Version when
// it published none.
func NewestPublished(rows []EventRow) PublishedData {
	var page PublishedData
	for _, r := range rows {
		var d PublishedData
		if r.Kind != KindPublished || json.Unmarshal(r.Data, &d) != nil || d.Version == 0 {
			continue
		}
		if page.Version == 0 || d.OutputName() == page.OutputName() {
			page = d
		}
	}
	return page
}
