package conversation_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// A reply whose key an earlier try holds, one Slack may have posted or one another replica is posting, tells the agent
// and leaves no second row: the try that lost it left the one row.
func TestAReplyHeldByAnEarlierTryTellsTheAgentAndAddsNoRow(t *testing.T) {
	w := newReplyWorld(t)
	w.mention("7")
	const why = "an earlier try may be in the thread already, and moor posts a reply once"
	w.fail = fmt.Errorf("reply: %w", &domain.SourceError{Reason: why, Err: domain.ErrReplyHeld})
	_, err := w.replica().Reply(context.Background(), "t1", "Added.")
	var refused conversation.Refusal
	if !errors.As(err, &refused) || string(refused) != "Not posted: "+why+"." {
		t.Errorf("the agent was told %v, want %q", err, "Not posted: "+why+".")
	}
	if got := w.errors(); len(got) != 0 {
		t.Errorf("rows %q, want none for a held reply", got)
	}
}

func TestNoMentionNamesBothSurfaces(t *testing.T) {
	for _, surface := range []string{"GitHub", "Slack"} {
		if !strings.Contains(conversation.NoMention, surface) {
			t.Errorf("%q names no %s", conversation.NoMention, surface)
		}
	}
}
