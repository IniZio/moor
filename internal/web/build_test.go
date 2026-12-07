package web

import (
	"net/http"
	"strings"
	"testing"
)

func pageWithBuild(t *testing.T, build string, deps Deps, path string) string {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", Build: build}, deps)
	if err != nil {
		t.Fatal(err)
	}
	return get(h, path, "text/html", "Mia").Body.String()
}

func TestEveryPagesHeadNamesTheBuildServingIt(t *testing.T) {
	t.Parallel()
	for name, deps := range map[string]struct {
		deps Deps
		path string
	}{
		"the layout":       {Deps{}, "/nowhere"},
		"the sign-in page": {Deps{SignIn: fakeSignIn{}}, "/tasks"},
	} {
		body := pageWithBuild(t, "1.0.0-nightly.42", deps.deps, deps.path)
		head, _, _ := strings.Cut(body, "</head>")
		wantIn(t, name, head, `<meta name="moor-build" content="1.0.0-nightly.42">`)
	}
}

func TestABuildWithNoVersionIsNamedDev(t *testing.T) {
	t.Parallel()
	body := pageWithBuild(t, "", Deps{}, "/nowhere")
	wantIn(t, "the layout", body, `<meta name="moor-build" content="dev">`)
}

func TestTheHealthChecksDoNotNameTheBuild(t *testing.T) {
	t.Parallel()
	h, err := New(Config{UserHeader: "X-User", Build: "1.0.0-nightly.42"}, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		w := get(h, path, "", "")
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "nightly") {
			t.Errorf("%s: %d %q", path, w.Code, w.Body.String())
		}
	}
}
