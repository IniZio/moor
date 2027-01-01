package web

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// notBinding are scripts that bind no element: the registry, the stream watchdog, the morph config, the service worker, and
// the two that serve every request of the document (a busy button, a failed change) from one listener on it.
var notBinding = []string{"behaviours.js", "busy.js", "failed.js", "live.js", "morph.js", "sw.js"}

// bundled and vendored scripts are built or copied in by make assets, not written by hand.
var bundled = []string{"term.js", "boxterm.js", "screen.js", "editor-cm.js"}

// handWritten names the scripts in static/ that someone writes by hand and that bind elements.
func handWritten(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("static/*.js")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		name := filepath.Base(f)
		if !strings.HasSuffix(name, ".min.js") && !slices.Contains(bundled, name) && !slices.Contains(notBinding, name) {
			names = append(names, name)
		}
	}
	return names
}

func TestEveryPortalScriptIsABehaviour(t *testing.T) {
	for _, name := range handWritten(t) {
		src, err := os.ReadFile(filepath.Join("static", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), "moor.behaviour(") {
			t.Errorf("static/%s binds on its own: register it with moor.behaviour(name, fn) and name it with data-behaviour in the template (see CONTRIBUTING.md, Portal browser code).", name)
		}
	}
}
