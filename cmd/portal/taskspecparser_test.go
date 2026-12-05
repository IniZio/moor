package main

import (
	"errors"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskSpecTheParserRefusesComesBackAsLinesAPersonReads(t *testing.T) {
	t.Parallel()
	_, err := taskSpecParser{}.Parse("name: Review\nbogus: 1\n")
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) || len(invalid.Problems) == 0 || invalid.Problems[0].Line == 0 {
		t.Fatalf("%v", err)
	}
	if _, err := (taskSpecParser{}).Parse("name: Review\non:\n  workflow_dispatch: {}\nprompt: Review it.\n"); err != nil {
		t.Fatalf("a good spec: %v", err)
	}
}

func TestAnOwnSpecKeepsAnExpressionInItsPromptWordForWord(t *testing.T) {
	t.Parallel()
	const prompt = "Fix ${{ env.X }} today."
	spec, err := taskSpecParser{}.ParseOwn("name: Fix\non:\n  workflow_dispatch: {}\nprompt: " + strconv.Quote(prompt) + "\n")
	if err != nil {
		t.Fatalf("an own spec: %v", err)
	}
	if spec.Prompt != prompt {
		t.Fatalf("prompt read back as %q", spec.Prompt)
	}
}
