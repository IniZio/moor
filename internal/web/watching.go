package web

import (
	"context"
	"encoding/json"
	"strings"
)

type watchPick struct {
	Scope, Name string
	On          bool
}

func (p watchPick) noun() string {
	if strings.HasPrefix(p.Scope, "spec:") {
		return "this saved task"
	}
	return p.Name
}

func (p watchPick) label() string {
	if p.On {
		return "Stop watching " + p.noun()
	}
	return "Watch " + p.noun()
}

func (p watchPick) vals(view string) string {
	level := "all"
	if p.On {
		level = "participating"
	}
	b, _ := json.Marshal(map[string]string{"scope": p.Scope, "label": p.Name, "level": level, "view": view})
	return string(b)
}

func stopVals(scope, name string) string {
	b, _ := json.Marshal(map[string]string{"scope": scope, "label": name, "level": "participating"})
	return string(b)
}

func (s *server) watchPickFor(ctx context.Context, scope, name string) *watchPick {
	if s.deps.Notify == nil {
		return nil
	}
	all, err := s.deps.Notify.Watches(ctx)
	if err != nil {
		return nil
	}
	return &watchPick{Scope: scope, Name: name, On: all[personOf(ctx)][scope]}
}
