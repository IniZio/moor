package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// specPortal answers a read of Box api's lines with version 2 of text, and a save with version 3, keeping each save.
func specPortal(t *testing.T, text string) (*httptest.Server, *[]boxAsk) {
	t.Helper()
	var saves []boxAsk
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/boxes/api/spec" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			saves = append(saves, boxAsk{r.Method, r.URL.Path, string(b)})
			_, _ = io.WriteString(w, `{"version":3}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"text": text, "version": 2})
	}))
	t.Cleanup(srv.Close)
	return srv, &saves
}

func TestBoxSpecPrintsTheBoxsOwnLines(t *testing.T) {
	const text = "permissions:\n  hosts:\n    - docs.example.org\n"
	srv, saves := specPortal(t, text)
	out, errText, code := run(t, srv, "box", "spec", "api")
	if code != 0 || out != text || errText != "" || len(*saves) != 0 {
		t.Errorf("exit %d, out %q, err %q, saves %v, want the lines as stored", code, out, errText, *saves)
	}
}

func TestBoxSpecWithAFileSavesItOverTheVersionItRead(t *testing.T) {
	srv, saves := specPortal(t, "permissions:\n  hosts: [docs.example.org]\n")
	path := filepath.Join(t.TempDir(), "box.yaml")
	const next = "permissions:\n  hosts: [status.example.org]\n"
	if err := os.WriteFile(path, []byte(next), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errText, code := run(t, srv, "box", "spec", "api", "-f", path)
	if code != 0 || out != "Saved Box api's lines as v3.\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
	var sent struct {
		Base int
		Text string
	}
	if len(*saves) != 1 || json.Unmarshal([]byte((*saves)[0].body), &sent) != nil || sent.Base != 2 || sent.Text != next {
		t.Errorf("the portal heard %v, want one save of the file over version 2", *saves)
	}
}

func TestBoxSpecPrintsEachRefusedLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"errors":[{"line":3,"message":"api.openai.com is a model vendor's host, which only the desk proxy reaches"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"text":"","version":0}`)
	}))
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "box.yaml")
	if err := os.WriteFile(path, []byte("permissions:\n  hosts:\n    - api.openai.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errText, code := run(t, srv, "box", "spec", "api", "-f", path)
	if code != 1 || out != "" || errText != "moor: line 3: api.openai.com is a model vendor's host, which only the desk proxy reaches\n" {
		t.Errorf("exit %d, out %q, err %q, want the refused line on stderr", code, out, errText)
	}
}
