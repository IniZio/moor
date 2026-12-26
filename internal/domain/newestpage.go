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
// it published none. Its Raised, Counts and Worst are those of the task's newest published row of any output, since each
// row records how the task's cases stand once its version is in.
func NewestPublished(rows []EventRow) PublishedData {
	var page, newest PublishedData
	for _, r := range rows {
		var d PublishedData
		if r.Kind != KindPublished || json.Unmarshal(r.Data, &d) != nil || d.Version == 0 {
			continue
		}
		newest = d
		if page.Version == 0 || d.OutputName() == page.OutputName() {
			page = d
		}
	}
	page.Raised, page.Counts, page.Worst = newest.Raised, newest.Counts, newest.Worst
	return page
}
