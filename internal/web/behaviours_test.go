package web

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// notYetBehaviours is today's hand-written scripts that still bind at load. It only shrinks.
var notYetBehaviours = []string{"machines.js", "settings.js"}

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

func TestEveryPortalScriptIsABehaviourOrOnTheMigrationList(t *testing.T) {
	for _, name := range handWritten(t) {
		src, err := os.ReadFile(filepath.Join("static", name))
		if err != nil {
			t.Fatal(err)
		}
		isBehaviour, listed := strings.Contains(string(src), "moor.behaviour("), slices.Contains(notYetBehaviours, name)
		switch {
		case !isBehaviour && !listed:
			t.Errorf("static/%s binds on its own: register it with moor.behaviour(name, fn) and name it with data-behaviour in the template (see CONTRIBUTING.md, Portal browser code).", name)
		case isBehaviour && listed:
			t.Errorf("static/%s is a behaviour now: delete it from notYetBehaviours in behaviours_test.go so the list only shrinks.", name)
		}
	}
	for _, name := range notYetBehaviours {
		if _, err := os.Stat(filepath.Join("static", name)); err != nil {
			t.Errorf("notYetBehaviours names static/%s, which does not exist: delete the name from the list.", name)
		}
	}
}
