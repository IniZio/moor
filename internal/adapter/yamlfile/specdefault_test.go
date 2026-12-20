package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

func TestASpecWithAMalformedPromptDefaultIsRefusedAtSave(t *testing.T) {
	in := "name: a\non:\n  workflow_dispatch:\nprompt: |\n  first\n  ${{ event.pull_request.number || none }}\n"
	_, err := yamlfile.ParseTaskSpec([]byte(in))
	var pe yamlfile.ParseErrors
	if !errors.As(err, &pe) || len(pe) == 0 {
		t.Fatalf("err = %v, want a parse error", err)
	}
	if pe[0].Line != 6 || !strings.Contains(pe[0].Msg, "event.pull_request.number || none") {
		t.Errorf("got line %d %q, want line 6 naming the expression", pe[0].Line, pe[0].Msg)
	}
}

func TestASpecWithAPromptDefaultIsSaved(t *testing.T) {
	in := "name: a\non:\n  workflow_dispatch:\nprompt: |\n  Pull request: ${{ event.pull_request.html_url || 'none' }}\n"
	if _, err := yamlfile.ParseTaskSpec([]byte(in)); err != nil {
		t.Fatal(err)
	}
}
