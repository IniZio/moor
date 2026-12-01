package web

import (
	"github.com/IniZio/moor/internal/domain"
)

// actionsView says which buttons the header shows.
type actionsView struct {
	Cancel bool
	End    bool
	Rerun  bool
}

func actionsOf(t domain.Task) actionsView {
	return actionsView{
		Cancel: t.State.Live(),
		End:    t.Event == nil && t.State == domain.Running,
		Rerun:  (t.Event == nil || t.RunByHand()) && t.State == domain.Failed,
	}
}
