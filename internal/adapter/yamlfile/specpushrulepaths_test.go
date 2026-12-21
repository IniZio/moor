package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

func TestAPushRuleWithAnEmptyPathsListIsRefused(t *testing.T) {
	_, err := yamlfile.ParseTaskSpec(pushRuleSpec("    oursky/os-agent:", "      - push: {branches: [docs], paths: []}"))
	if err == nil || !strings.Contains(err.Error(), "paths") {
		t.Fatalf("paths: [] gave %v, want a refusal that names paths", err)
	}
}
