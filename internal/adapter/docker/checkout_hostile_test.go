package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestACheckoutRunsNothingAGitModulesFileWrites feeds the checkout .gitmodules values written to run a command: each
// would create the marker file. Whatever the checkout gives, the marker must not exist, and a url moor does not read
// fails the checkout rather than being skipped.
func TestACheckoutRunsNothingAGitModulesFileWrites(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		modules    func(host, marker string) string
		path       string
		failClosed bool
	}{
		{"url after a blank", func(_, m string) string {
			return "[submodule \"x\"]\n\tpath = x\n\turl = \" --upload-pack=touch " + m + ";\"\n"
		}, "x", true},
		{"url as an option", func(_, m string) string {
			return "[submodule \"x\"]\n\tpath = x\n\turl = --upload-pack=touch " + m + "\n"
		}, "x", true},
		{"ssh option after a blank", func(_, m string) string {
			return "[submodule \"x\"]\n\tpath = x\n\turl = \" -oProxyCommand=touch " + m + "\"\n"
		}, "x", true},
		{"url with a newline", func(h, m string) string {
			return "[submodule \"x\"]\n\tpath = x\n\turl = \"http://" + h + "/a/b\\n--upload-pack=touch " + m + "\"\n"
		}, "x", true},
		{"url in no form moor reads", func(_, m string) string {
			return "[submodule \"x\"]\n\tpath = x\n\turl = \"ext::sh -c touch% " + m + "\"\n"
		}, "x", true},
		{"path as an option", func(h, m string) string {
			return "[submodule \"x\"]\n\tpath = --upload-pack=touch " + m + "\n\turl = http://" + h + "/example-org/calibration.git\n"
		}, "--upload-pack=touch MARK", false},
		{"path with shell", func(h, m string) string {
			return "[submodule \"x\"]\n\tpath = \"a b'c;$(touch " + m + ")\"\n\turl = http://" + h + "/example-org/calibration.git\n"
		}, "a b'c;$(touch MARK)", false},
		{"name with shell", func(h, m string) string {
			return "[submodule \"n b'c;$(touch " + m + ")\"]\n\tpath = x\n\turl = http://" + h + "/example-org/calibration.git\n"
		}, "x", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			marker := filepath.Join(t.TempDir(), "PWNED")
			url, host := servedApp(t, nil, nil, func(h string) string { return c.modules(h, marker) }, strings.ReplaceAll(c.path, "MARK", marker))
			_, out, err := runCheckoutScript(t, url, host)
			if _, statErr := os.Stat(marker); statErr == nil {
				t.Fatalf("the checkout ran a command .gitmodules wrote (gave %v): %s", err, out)
			}
			if c.failClosed && err == nil {
				t.Fatalf("the checkout passed over a url moor does not read, want it failed: %s", out)
			}
		})
	}
}

// TestACheckoutTakesNoMarkFromABodyOrAURL serves a refusal whose url and body hold the mark's name but whose headers
// carry no mark: the checkout fails as on any unmarked refusal.
func TestACheckoutTakesNoMarkFromABodyOrAURL(t *testing.T) {
	t.Parallel()
	url, host := servedApp(t, nil, []string{"X-Left-Out:"}, func(h string) string {
		return "[submodule \"lib\"]\n\tpath = lib\n\turl = http://" + h + "/X-Left-Out:/lib.git\n"
	}, "lib")
	if _, out, err := runCheckoutScript(t, url, host); err == nil {
		t.Fatalf("the checkout took a mark from a refusal's url or body: %s", out)
	}
}
