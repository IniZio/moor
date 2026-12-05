package main

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskSpecTheParserRefusesComesBackAsLinesAPersonReads(t *testing.T) {
	_, err := taskSpecParser{}.Parse("name: Review\nbogus: 1\n")
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) || len(invalid.Problems) == 0 || invalid.Problems[0].Line == 0 {
		t.Fatalf("%v", err)
	}
	if _, err := (taskSpecParser{}).Parse("name: Review\non:\n  workflow_dispatch: {}\nprompt: Review it.\n"); err != nil {
		t.Fatalf("a good spec: %v", err)
	}
}
