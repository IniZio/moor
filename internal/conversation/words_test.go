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

// A fault with no words of its own reads as the fixed sentence and shows no address or path; a refusal moor words
// itself reads in its own words, which an agent acts on.
func TestWordsGiveARefusalItsOwnWordsAndAFaultTheFixedSentence(t *testing.T) {
	t.Parallel()
	const fixed = "moor could not read the task"
	fault := errors.New("load task 7: dial tcp 10.1.2.3:5432: connect: connection refused; open /var/lib/moor/x")
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"a store fault":           {fault, fixed},
		"a wrapped fault":         {fmt.Errorf("ask 3: %w", fault), fixed},
		"a refusal":               {conversation.Refusal("Not posted: Slack refused the token."), "Not posted: Slack refused the token."},
		"a credential refusal":    {fmt.Errorf("token: %w", &domain.RefusedError{Reason: "the GitHub App is not installed on example-org"}), "the GitHub App is not installed on example-org"},
		"a start refusal":         {&domain.StartRefusedError{Reason: "the inputs do not fit", Case: "shop-web"}, "case shop-web: the inputs do not fit"},
		"a source's reason":       {&domain.SourceError{Reason: "GitHub answered 503", Err: fault}, "GitHub answered 503"},
		"a refused transition":    {fmt.Errorf("%w: the task ended", domain.ErrRefused), "transition refused: the task ended"},
		"a seat another one held": {conversation.SeatHeld("Mia"), "Mia has the keyboard."},
	} {
		got := conversation.Words(context.Background(), c.err, fixed, "test fault", "task", "7")
		if got != c.want || strings.Contains(got, "10.1.2.3") || strings.Contains(got, "/var/lib/moor") {
			t.Errorf("%s: reads %q, want %q", name, got, c.want)
		}
	}
}
