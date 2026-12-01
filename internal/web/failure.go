package web

import (
	"github.com/IniZio/moor/internal/domain"
)

type failView struct {
	Part   string
	Key    string
	Line   string
	Next   string
	Reason string
}

func failOf(t domain.Task, tl *timeline) *failView {
	if t.State != domain.Failed {
		return nil
	}
	key := tl.endedIn
	if key == "" {
		key = partAgent
	}
	return &failView{Part: partNames[key], Key: key, Reason: t.Failure}
}
