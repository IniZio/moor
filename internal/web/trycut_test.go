package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// laterCaseRefused are the start refusals of a Try's later case, which the first case started before, as the Try
// returns them, and the words each reads as.
var laterCaseRefused = map[string]struct {
	err  error
	want string
}{
	"a repository the person cannot act on": {
		&domain.ArmStartError{Arm: domain.ArmCand, Case: "example-org/private", Err: &domain.CannotActError{Why: "You cannot start a task on example-org/private."}},
		"start cand of example-org/private: You cannot start a task on example-org/private.",
	},
	"a case that is no repository": {
		&domain.ArmStartError{Arm: domain.ArmCand, Case: "nope", Err: fmt.Errorf("read the repository: %w", domain.ErrBadRepo)},
		"start cand of nope: " + msgBadRepo,
	},
	"inputs the saved task does not take": {
		&domain.ArmStartError{Arm: domain.ArmBase, Case: "example-org/shop-web", Err: noColour},
		"start base of example-org/shop-web: " + noColour.Error() + ".",
	},
}

var noColour = &domain.InputsError{Why: "there is no input \"colour\"", Declared: []domain.Input{{Name: "env"}}}

func TestATryCutShortByARefusalOfALaterCaseSaysTheRefusal(t *testing.T) {
	t.Parallel()
	for name, c := range laterCaseRefused {
		s := &server{deps: Deps{HomeTries: cutTry{err: c.err}}}
		w := httptest.NewRecorder()
		s.startTryOf(w, httptest.NewRequest(http.MethodPost, "/", nil), domain.TryStart{Spec: "audit"})
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if got, _ := out["failed"].(string); got != c.want {
			t.Errorf("%s: the Try page reads %q, want %q", name, got, c.want)
		}
		res, _, err := personScope{}.tryStart(context.Background(), s, tryStartArgs{Spec: "audit"})
		if err != nil {
			t.Fatal(err)
		}
		text, _ := res.Content[0].(*mcp.TextContent)
		if text == nil || !strings.Contains(text.Text, "not every task started: "+c.want+"\n") {
			t.Errorf("%s: try_start reads %#v, want %q", name, res.Content[0], c.want)
		}
	}
}
