package main

import (
	"context"
	"strings"

	"github.com/IniZio/moor/internal/adapter/transcript"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

// Transcript reads the lines of the transcript the host holds that its tail has not read, as the desk's reader does.
func (h *fakeHost) Transcript(_ string, harness string) runner.TranscriptTail {
	rd, ok := transcript.For(harness)
	if !ok || rd.Parser == nil {
		return nil
	}
	return &fakeTail{h: h, p: rd.Parser()}
}

type fakeTail struct {
	h    *fakeHost
	p    transcript.Parser
	read int
}

func (t *fakeTail) Next(context.Context) ([]domain.TranscriptRow, error) {
	t.h.mu.Lock()
	lines := strings.SplitAfter(t.h.transcript, "\n")
	t.h.mu.Unlock()
	var items []transcript.Item
	for ; t.read < len(lines); t.read++ {
		items = append(items, t.p.Line([]byte(lines[t.read]))...)
	}
	return transcript.Rows(items), nil
}
