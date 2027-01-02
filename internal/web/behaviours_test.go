package web

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// notBinding are scripts that bind no element: the registry, the stream watchdog, the morph config, the service worker, and
// the two that serve every request of the document (a busy button, a failed change) from one listener on it.
var notBinding = []string{"behaviours.js", "boost.js", "busy.js", "failed.js", "live.js", "morph.js", "sw.js"}

// bundled and vendored scripts are built or copied in by make assets, not written by hand.
var bundled = []string{"screen.js", "editor-cm.js"}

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

var editorHost = regexp.MustCompile(`class=("[^"]*\bcm-host\b|\{[^}]*\bcm(Host|Short)Class\b)`)

func TestOnlyEditorFieldDrawsAnEditorsBox(t *testing.T) {
	files, err := filepath.Glob("*.templ")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if editorHost.MatchString(line) {
				t.Errorf("%s:%d draws the editor's box itself: use @editorField, which asks for the editor's script and leaves the text in a plain field until the editor stands.", name, i+1)
			}
		}
	}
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
