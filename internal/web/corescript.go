package web

import (
	"bytes"
	"net/http"
)

const coreScriptPath = "/static/core.js"

// coreScripts redraw a page and keep what a person has open through the redraw. They travel as one file, in this order,
// so a page never has the redraw without the part that protects an open shell from it.
var coreScripts = []string{"htmx.min.js", "behaviours.js", "htmx-ext-sse.min.js", "idiomorph-ext.min.js", "morph.js", "live.js"}

func (s *server) coreScript(w http.ResponseWriter, _ *http.Request) {
	var all bytes.Buffer
	for _, name := range coreScripts {
		part, err := staticFiles.ReadFile("static/" + name)
		if err != nil {
			http.Error(w, msgServerError, http.StatusInternalServerError)
			return
		}
		all.Write(part)
		all.WriteString("\n;\n")
	}
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write(all.Bytes())
}
