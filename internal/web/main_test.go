package web

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain builds static/app.css when a fresh checkout lacks it. Git ignores the file, so a bare go test in a new
// worktree would otherwise fail TestAppCSSIsBuiltWithTheReset for a change that never touched CSS. It runs the
// Makefile rule that make test and the portal image build use. A failed build is reported and the tests go on.
func TestMain(m *testing.M) {
	if _, err := os.Stat("static/app.css"); err != nil {
		out, err := exec.Command("make", "--no-print-directory", "-C", "../..", "internal/web/static/app.css").CombinedOutput()
		if err != nil {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			fmt.Fprintf(os.Stderr, "static/app.css is missing and make internal/web/static/app.css failed (%v): %s\n", err, lines[len(lines)-1])
		}
	}
	os.Exit(m.Run())
}
