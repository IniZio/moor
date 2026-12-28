package web

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// faultWords is what err reads as to a person or an agent: the words of a refusal to start, as a Run answers it, else
// those of conversation.Words. A Try cut short at one case keeps which arm of which case did not start.
func faultWords(ctx context.Context, err error, fallback, what string, args ...any) string {
	return wordsBy(ctx, conversation.Words, err, fallback, what, args...)
}

// renderWords is faultWords for a page that reads the same fault on each render, which logs it at Debug.
func renderWords(ctx context.Context, err error, fallback, what string, args ...any) string {
	return wordsBy(ctx, conversation.RenderWords, err, fallback, what, args...)
}

type wordsFunc func(ctx context.Context, err error, fallback, what string, args ...any) string

func wordsBy(ctx context.Context, rest wordsFunc, err error, fallback, what string, args ...any) string {
	if arm, ok := errors.AsType[*domain.ArmStartError](err); ok {
		return fmt.Sprintf("start %s of %s: %s", arm.Arm, arm.Case, wordsBy(ctx, rest, arm.Err, fallback, what, args...))
	}
	if msg, status := runRefusal(err); status != 0 {
		return msg
	}
	return rest(ctx, err, fallback, what, args...)
}
