package web

import (
	"encoding/json"

	"github.com/a-h/templ"
)

// undoAction is the request an Undo button sends to take back what a toast reported. The zero value is no Undo.
type undoAction struct {
	Method, URL, Vals string
	// Params limits the form fields sent, for a route that reads only some.
	Params string
}

func (u undoAction) attrs() templ.Attributes {
	a := templ.Attributes{"hx-" + u.Method: u.URL, "hx-vals": u.Vals}
	if u.Params != "" {
		a["hx-params"] = u.Params
	}
	return a
}

// undoDone puts back the ended tasks that were marked done, which Mark done on one card and Mark all done share.
func undoDone(vals string) undoAction {
	return undoAction{Method: "post", URL: "/inbox/done/undo", Vals: vals}
}

// undoStop watches a scope again after Stop watching.
func undoStop(scope, name string) undoAction {
	b, _ := json.Marshal(map[string]string{"scope": scope, "label": name, "level": "all"})
	return undoAction{Method: "put", URL: "/api/notify/levels", Vals: string(b), Params: "level,scope,label"}
}
