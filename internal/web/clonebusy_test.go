package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestACloneOnABusyMachineSaysItIsBusyAndToCallAgain(t *testing.T) {
	t.Parallel()
	busy := fmt.Errorf("forge clone of github.com/example-org/shop-web in 7: %w", &wire.Error{Code: wire.CodeBusy, Msg: "this machine is restarting for an update"})
	s := &server{deps: Deps{Forge: faultyForge{busy}}}
	w := httptest.NewRecorder()
	s.forgeCloneHere(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"host":"github.com","repo":"example-org/shop-web"}`)), "7")
	var out map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if want := "the clone did not start, as the task's machine is busy: this machine is restarting for an update"; w.Code != http.StatusServiceUnavailable || out["error"] != want {
		t.Errorf("a busy machine answers %d %q, want 503 %q", w.Code, out["error"], want)
	}
}
