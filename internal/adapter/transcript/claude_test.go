package transcript

import (
	"os"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheClaudeReaderCountsEachToolCallAndReplyOnceAndLeavesCacheReadsOut(t *testing.T) {
	r, ok := For("claude")
	if !ok {
		t.Fatal("claude has no reader")
	}
	f, err := os.Open("testdata/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	got, err := r.Read(f)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Usage{Steps: 4, Tokens: 1302 + 2505 + 100, Model: "claude-sonnet-5-1"}
	if got != want {
		t.Errorf("usage %+v, want %+v", got, want)
	}
}

func TestAHarnessWithNoReaderReportsNothing(t *testing.T) {
	if _, ok := For("grok"); ok {
		t.Error("grok has a reader, its transcript format was never read")
	}
}
