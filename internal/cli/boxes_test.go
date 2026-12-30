package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const boxesJSON = `{"boxes":[{"name":"t12","task":12,"title":"Fix the cart","started_by":"kai","state":"running","host":"engine-03","ssh":"t12.moor"},{"name":"t12-ui","task":12,"title":"Fix the cart","started_by":"kai","state":"asleep","host":"engine-03","ssh":"t12-ui.moor"}]}`

func boxesPortal(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/boxes" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBoxesPrintsALinePerBoxWithItsNameStateHostTaskAndOwner(t *testing.T) {
	out, errText, code := run(t, boxesPortal(t, boxesJSON), "boxes")
	want := "t12\trunning\tengine-03\tFix the cart\tkai\nt12-ui\tasleep\tengine-03\tFix the cart\tkai\n"
	if code != 0 || out != want {
		t.Errorf("exit %d, out %q (err %q), want %q", code, out, errText, want)
	}
}

// heldBoxJSON is a held Box as the portal lists it: no task and no ssh name, since nobody gets in through a task.
const heldBoxJSON = `{"boxes":[{"id":3,"name":"api","owner":"kai@example.com","title":"","started_by":"kai@example.com","started_by_login":"kai","state":"running","host":"engine-03"}]}`

func TestBoxesPrintsAHeldBoxWithItsOwnerAndNoTask(t *testing.T) {
	out, errText, code := run(t, boxesPortal(t, heldBoxJSON), "boxes")
	want := "api\trunning\tengine-03\t\tkai\n"
	if code != 0 || out != want {
		t.Errorf("exit %d, out %q (err %q), want %q", code, out, errText, want)
	}
	out, _, code = run(t, boxesPortal(t, heldBoxJSON), "boxes", "-json")
	if code != 0 || strings.TrimSpace(out) != heldBoxJSON {
		t.Errorf("exit %d, out %q, want the held Box as the API sent it", code, out)
	}
}

func TestBoxesWithJsonPrintsTheAnswerAsTheApiSentIt(t *testing.T) {
	out, _, code := run(t, boxesPortal(t, boxesJSON), "boxes", "-json")
	if code != 0 || strings.TrimSpace(out) != boxesJSON {
		t.Errorf("exit %d, out %q, want the API's JSON unchanged", code, out)
	}
}

func TestBoxesWithNoBoxPrintsNothingAndTheUsageNamesTheCommand(t *testing.T) {
	out, _, code := run(t, boxesPortal(t, `{"boxes":[]}`), "boxes")
	if code != 0 || out != "" {
		t.Errorf("exit %d, out %q, want nothing", code, out)
	}
	if _, errText, _ := run(t, boxesPortal(t, ""), "nonesuch"); !strings.Contains(errText, "moor boxes") {
		t.Errorf("the usage lacks moor boxes: %q", errText)
	}
}
