package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// errRawFault holds an internal address and a path, as a store, network or runner fault does.
var errRawFault = errors.New("dial tcp 10.1.2.3:5432: connect: connection refused; open /var/lib/moor/x")

// refusedApp is a refusal in moor's words, which an agent acts on and must read whole.
var refusedApp = &domain.RefusedError{Reason: "the GitHub App is not installed on example-org"}

type faultyPrompts struct{ err error }

func (f faultyPrompts) PromptForge(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) {
	return nil, 0, f.err
}

type faultyForge struct{ err error }

func (f faultyForge) ForgeClone(context.Context, domain.TaskID, domain.Repo, string) (wire.ForgeCloneReply, error) {
	return wire.ForgeCloneReply{}, f.err
}

type cutTry struct {
	triesFake
	err error
}

func (c cutTry) StartTry(context.Context, domain.TryStart, domain.Person, domain.Sight) (domain.TryID, error) {
	return 5, c.err
}

type faultyBody struct{}

func (faultyBody) Read([]byte) (int, error) { return 0, errRawFault }

// shown is what each site that read a failed call shows its reader.
func shown(t *testing.T, err error) map[string]string {
	t.Helper()
	repo := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	s := &server{deps: Deps{PromptSettings: faultyPrompts{err}, Forge: faultyForge{err}, HomeTries: cutTry{err: err}}}
	errorOf := func(w *httptest.ResponseRecorder, key string) string {
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		got, _ := out[key].(string)
		return got
	}
	clone := httptest.NewRecorder()
	s.forgeCloneHere(clone, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"host":"github.com","repo":"example-org/shop-web"}`)), "7")
	try := httptest.NewRecorder()
	s.startTryOf(try, httptest.NewRequest(http.MethodPost, "/", nil), domain.TryStart{Spec: "audit"})
	return map[string]string{
		"link lines": strings.Join(s.linkLines(context.Background(), domain.SpecChange{Repo: repo}), "\n"),
		"clone":      errorOf(clone, "error"),
		"try":        errorOf(try, "failed"),
	}
}

func TestAFaultReadsInMoorsWordsAndARefusalInItsOwn(t *testing.T) {
	t.Parallel()
	fixed := map[string]string{
		"link lines": "What Apply gives this thread could not be read: moor could not read the repository's settings",
		"clone":      "the clone did not finish",
		"try":        tryCutShort,
	}
	for site, got := range shown(t, errRawFault) {
		if got != fixed[site] {
			t.Errorf("%s: a fault reads %q, want %q", site, got, fixed[site])
		}
	}
	for site, got := range shown(t, refusedApp) {
		if !strings.Contains(got, refusedApp.Reason) {
			t.Errorf("%s: a refusal reads %q, want its words %q", site, got, refusedApp.Reason)
		}
	}
}

func TestAnAskWhoseBodyCannotBeReadShowsNoAddress(t *testing.T) {
	t.Parallel()
	s := &server{deps: Deps{Forge: faultyForge{errRawFault}}}
	for name, c := range map[string]struct {
		run  func(http.ResponseWriter, *http.Request, domain.TaskID)
		want string
	}{
		"exec":  {s.execOpHere, "moor could not read the exec ask"},
		"clone": {s.forgeCloneHere, "moor could not read the clone ask"},
	} {
		w := httptest.NewRecorder()
		c.run(w, httptest.NewRequest(http.MethodPost, "/", io.NopCloser(faultyBody{})), "7")
		var out map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out["error"] != c.want {
			t.Errorf("%s: answers %q, want %q", name, out["error"], c.want)
		}
	}
}
