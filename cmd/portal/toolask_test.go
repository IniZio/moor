package main

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// agentCall is what one call of a task's ask or propose tool left, made with the task's own token as its agent makes
// it: the sentence its model reads, whether the tool refused, and the ask of the task with the call's kind and text,
// the newest of them, read back from the store. ask is zero when the call kept none, as a refused call or a proposal a
// Try keeps apart.
type agentCall struct {
	said    string
	refused bool
	ask     domain.Ask
}

// callAsTask calls tool of task id with args, and reads back the ask of kind and text.
func (a *app) callAsTask(id, tool string, args map[string]any, kind domain.AskKind, text string) agentCall {
	a.t.Helper()
	said, refused := toolText(a.t, a.do(toolCallWith(id, a.taskToken(id), tool, args)))
	got := agentCall{said: said, refused: refused}
	if refused {
		return got
	}
	asks, err := a.store().Asks(context.Background(), domain.TaskID(id))
	if err != nil {
		a.t.Fatalf("asks of %s: %v", id, err)
	}
	for _, ask := range asks {
		if ask.Kind == kind && strings.TrimSpace(ask.Text) == strings.TrimSpace(text) && ask.ID > got.ask.ID {
			got.ask = ask
		}
	}
	return got
}

// opened is the ask the call opened or found, and fails the test when the tool refused or kept none.
func (c agentCall) opened(t *testing.T) domain.Ask {
	t.Helper()
	if c.refused || c.ask.ID == 0 {
		t.Fatalf("the tool said %q (refused %v) and kept no ask", c.said, c.refused)
	}
	return c.ask
}

// refuses fails the test unless the tool refused in a sentence that holds each part.
func (c agentCall) refuses(t *testing.T, parts ...string) {
	t.Helper()
	if !c.refused {
		t.Fatalf("the tool said %q, want a refusal", c.said)
	}
	for _, p := range parts {
		if !strings.Contains(c.said, p) {
			t.Errorf("the refusal %q lacks %q", c.said, p)
		}
	}
}

// askTool calls the ask tool of task id with text and two answers to pick from.
func (a *app) askTool(id, text string) agentCall {
	a.t.Helper()
	return a.callAsTask(id, "ask", map[string]any{"question": text, "options": []string{"hello", "howdy"}}, domain.AskQuestion, text)
}

// asked is the open ask the ask tool of task id opened or found for text.
func (a *app) asked(id, text string) domain.Ask {
	a.t.Helper()
	ask := a.askTool(id, text).opened(a.t)
	if !ask.Open() {
		a.t.Fatalf("ask %+v, want it open", ask)
	}
	return ask
}
