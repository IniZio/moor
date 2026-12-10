package web

import (
	"github.com/IniZio/moor/internal/domain"
)

// actionsView says which buttons the header shows.
type actionsView struct {
	Cancel bool
	End    bool
	Rerun  bool
	Repost bool
	// SaveAs offers Save as a task on a task whose own spec is stored.
	SaveAs bool
}

// actionsOf offers Re-run on every ended task. An event task re-runs as a Run of its spec, so it needs one. A draft
// would re-run the saved spec, not the text tried, so it is tried again from the editor instead.
func actionsOf(t domain.Task) actionsView {
	return actionsView{
		Cancel: t.State.Live(),
		End:    t.Event == nil && t.State == domain.Running,
		Rerun:  !t.State.Live() && t.DraftOf == "" && (t.Event == nil || t.Spec != nil),
	}
}
