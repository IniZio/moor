package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// portal serves the routes the commands call, with the shapes the real portal sends.
func portal(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	mux := http.NewServeMux()
	jsonOf := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			seen = append(seen, r.Method+" "+r.URL.RequestURI()+" "+string(b))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	mux.HandleFunc("GET /api/tasks", jsonOf(200, `{"tasks":[{"id":"7","title":"Add a coupon","state":"done","why":"ended, not opened since"}],"more":false}`))
	mux.HandleFunc("GET /api/tasks/7/asks", jsonOf(200, `{"asks":[
		{"id":3,"kind":"question","text":"Which branch?","options":["main","dev"],"answered":false},
		{"id":2,"kind":"question","text":"Ship it?","options":[],"answered":true,"answer":"yes"}]}`))
	mux.HandleFunc("POST /api/tasks/7/asks/3/answer", jsonOf(200, `{"id":3}`))
	mux.HandleFunc("POST /api/tasks/7/asks/2/answer", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "the ask is already answered", http.StatusConflict)
	})
	mux.HandleFunc("POST /api/tries", jsonOf(201, `{"id":12,"url":"/tries/12"}`))
	row := `{"case":"login","arm":"home","task":"31","verdict":"pass","steps":14,"tokens":9100,"minutes":2.5,"asks":1,"refusals":0},
		{"case":"login","arm":"base","task":"32","verdict":"fail","steps":null,"tokens":null,"minutes":null,"asks":0,"refusals":2}`
	mux.HandleFunc("GET /api/tries/12", jsonOf(200, `{"id":12,"delta":"home passes 1 more","rows":[`+row+`]}`))
	mux.HandleFunc("GET /api/experiments/fast", jsonOf(200, `{"experiment":"fast","arms":[],"rows":[`+row+`]}`))
	mux.HandleFunc("GET /api/tasks/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: tasks\ndata: 5.40\n\nevent: tasks\ndata: 5.41\n\n")
	})
	mux.HandleFunc("GET /api/tasks/7/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "id: 1\nevent: row\ndata: {\"kind\":\"state\"}\n\n")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &seen
}

func run(t *testing.T, srv *httptest.Server, args ...string) (string, string, int) {
	t.Helper()
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "moor"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "moor", "session.json"), []byte(`{"portal":"`+srv.URL+`","token":"tok"}`), 0o600)
	var out, errb bytes.Buffer
	code := Run(context.Background(), args, Env{ConfigDir: dir, In: strings.NewReader(""), Out: &out, Err: &errb, Getenv: func(string) string { return "" }})
	return out.String(), errb.String(), code
}

func fields(line string) []string { return strings.Fields(line) }

func TestAskWithNothingListsWhatIsForMe(t *testing.T) {
	srv, seen := portal(t)
	out, _, code := run(t, srv, "ask")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 2 || !strings.Contains(lines[1], "#7") || !strings.Contains(lines[1], "ended, not opened since") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if !strings.HasPrefix((*seen)[0], "GET /api/tasks?for=you") {
		t.Errorf("asked %v", *seen)
	}
}

func TestAskOfATaskTablesItsAsksOpenOnesWithOptionsAnsweredOnesWithTheAnswer(t *testing.T) {
	srv, _ := portal(t)
	out, _, code := run(t, srv, "ask", "7")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 3 {
		t.Fatalf("exit %d: %q", code, out)
	}
	if got := fields(lines[1]); got[0] != "3" || got[2] != "open" || !strings.Contains(lines[1], "main | dev") {
		t.Errorf("open row %q", lines[1])
	}
	if got := fields(lines[2]); got[0] != "2" || got[2] != "answered" || got[len(got)-1] != "yes" {
		t.Errorf("answered row %q", lines[2])
	}
}

func TestAskAnswersAndSaysThePortalsReasonWhenItRefuses(t *testing.T) {
	srv, seen := portal(t)
	out, _, code := run(t, srv, "ask", "7", "3", "use", "main")
	if code != 0 || !strings.Contains(out, "answered ask 3") || !strings.Contains((*seen)[0], `{"answer":"use main"}`) {
		t.Fatalf("exit %d out %q seen %v", code, out, *seen)
	}
	_, errText, code := run(t, srv, "ask", "7", "2", "no")
	if code == 0 || !strings.Contains(errText, "the ask is already answered") {
		t.Errorf("exit %d err %q", code, errText)
	}
}

func TestTryStartsATryAndPrintsItsIDAndLink(t *testing.T) {
	srv, seen := portal(t)
	out, _, code := run(t, srv, "try", "review", "-home", "feat/x", "-case", "login", "-case", "logout", "-runs", "3")
	if code != 0 || strings.TrimSpace(out) != "try 12 "+srv.URL+"/tries/12" {
		t.Fatalf("exit %d: %q", code, out)
	}
	want := `{"base_ref":"","cases":["login","logout"],"home_ref":"feat/x","runs":3,"spec":"review"}`
	if !strings.HasSuffix((*seen)[0], want) {
		t.Errorf("sent %q", (*seen)[0])
	}
	if _, errText, code := run(t, srv, "try", "review"); code == 0 || !strings.Contains(errText, "usage:") {
		t.Errorf("a Try with no home: exit %d err %q", code, errText)
	}
}

func TestCompareTablesTheRowsOfATryAndOfAnExperiment(t *testing.T) {
	srv, _ := portal(t)
	for _, args := range [][]string{{"compare", "12"}, {"compare", "-experiment", "fast"}} {
		out, _, code := run(t, srv, args...)
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if code != 0 || len(lines) < 3 {
			t.Fatalf("%v exit %d: %q", args, code, out)
		}
		if got := fields(lines[1]); strings.Join(got, " ") != "login home #31 pass 14 9100 2.5 1 0" {
			t.Errorf("%v row %q", args, lines[1])
		}
		if got := fields(lines[2]); strings.Join(got, " ") != "login base #32 fail - - - 0 2" {
			t.Errorf("%v row %q", args, lines[2])
		}
	}
}

func TestListenPrintsALinePerEventOfTheListAndOfOneTask(t *testing.T) {
	srv, _ := portal(t)
	out, _, code := run(t, srv, "listen")
	if code != 0 || out != "tasks 5.40\ntasks 5.41\n" {
		t.Errorf("list: exit %d %q", code, out)
	}
	out, _, code = run(t, srv, "listen", "7")
	if code != 0 || out != "row {\"kind\":\"state\"}\n" {
		t.Errorf("task: exit %d %q", code, out)
	}
}
