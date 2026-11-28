//go:build realrun

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// The spec run: a real harness works the task of a scheduled spec on a repository, started by the spec's own paths.
// MOOR_SPEC_FILE names the spec in the home's tasks folder, MOOR_SPEC_START is run, for a Run through the portal, or
// schedule, for one firing of the schedule loop, and MOOR_SPEC_ALERTS a file of the Dependabot alerts the API serves.

func TestASpecRunsOnARepository(t *testing.T) {
	name, how := os.Getenv("MOOR_SPEC_FILE"), os.Getenv("MOOR_SPEC_START")
	if name == "" || (how != "run" && how != "schedule") {
		t.Skip("the spec run needs MOOR_SPEC_FILE and MOOR_SPEC_START=run|schedule")
	}
	alerts := json.RawMessage("[]")
	if f := os.Getenv("MOOR_SPEC_ALERTS"); f != "" {
		b, err := os.ReadFile(f)
		must(t, err)
		alerts = b
	}
	gh := &specGitHub{alerts: alerts, number: 300}
	rig := startEvidenceRig(t, func(next http.Handler) http.Handler { gh.next = next; return gh })
	path := filepath.Join(rig.home, "tasks", name)
	raw, err := os.ReadFile(path)
	must(t, err)
	t0 := time.Now()
	var id domain.TaskID
	if how == "run" {
		m := regexp.MustCompile(`(?m)^name: (.+)$`).FindSubmatch(raw)
		if m == nil {
			t.Fatalf("%s has no name", name)
		}
		var got struct {
			Task struct {
				ID string `json:"id"`
			} `json:"task"`
		}
		rig.pt.call(t, "POST", "/api/task-specs/"+strings.ReplaceAll(string(m[1]), " ", "%20")+"/run", map[string]string{"input": rig.repo}, &got)
		id = domain.TaskID(got.Task.ID)
	} else {
		at := nextMinute(t, time.Now())
		cron := fmt.Sprintf("cron: \"%d %d * * *\"", at.Minute(), at.Hour())
		must(t, os.WriteFile(path, regexp.MustCompile(`cron: "[^"]*"`).ReplaceAll(raw, []byte(cron)), 0o644))
		t.Logf("the schedule fires at %s (%s)", at.Format(time.RFC3339), cron)
		id = "1"
		eventually(t, 3*time.Minute, "the schedule started a task", func() bool {
			_, err := rig.db.Load(t.Context(), id)
			return err == nil
		})
	}
	rig.work(t, id, t0, "start="+how)
	gh.save(t, rig.out)
}

// The person's task: a real harness works a prompt that a person typed into the portal for the repository, with
// the same GitHub front, which records the pull requests it opens. MOOR_PERSON_PROMPT_FILE holds the prompt.
func TestAPersonsTaskOnARepository(t *testing.T) {
	f := os.Getenv("MOOR_PERSON_PROMPT_FILE")
	if f == "" {
		t.Skip("the person's task needs MOOR_PERSON_PROMPT_FILE")
	}
	prompt, err := os.ReadFile(f)
	must(t, err)
	gh := &specGitHub{alerts: json.RawMessage("[]"), number: 300}
	rig := startEvidenceRig(t, func(next http.Handler) http.Handler { gh.next = next; return gh })
	t0 := time.Now()
	var got struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	rig.pt.call(t, "POST", "/api/tasks", map[string]string{"repository": rig.repo, "prompt": string(prompt)}, &got)
	rig.work(t, domain.TaskID(got.Task.ID), t0, "start=person")
	gh.save(t, rig.out)
}

// save writes the pull requests opened and the calls the Box made into out, when it is set.
func (g *specGitHub) save(t *testing.T, out string) {
	t.Helper()
	if out == "" {
		return
	}
	b, _ := json.MarshalIndent(g.opened(), "", "  ")
	must(t, os.WriteFile(filepath.Join(out, "pulls.json"), b, 0o600))
	must(t, os.WriteFile(filepath.Join(out, "box-github-calls.txt"), []byte(strings.Join(g.log(), "\n")+"\n"), 0o600))
}

// nextMinute is the first minute, in the spec's zone, that starts at least 20 seconds from now.
func nextMinute(t *testing.T, now time.Time) time.Time {
	hk, err := time.LoadLocation("Asia/Hong_Kong")
	must(t, err)
	return now.Add(20 * time.Second).Truncate(time.Minute).Add(time.Minute).In(hk)
}

// specGitHub answers the calls the scheduled specs make that the fake GitHub does not know: the open pull requests,
// opening one, the Dependabot alerts, a commit's checks, and the public advisory database and other repositories'
// releases, which it reads from GitHub with no credential. It hands every other call to next and logs each one.
type specGitHub struct {
	next   http.Handler
	alerts json.RawMessage

	mu     sync.Mutex
	pulls  []map[string]any
	calls  []string
	number int
}

func (g *specGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.calls = append(g.calls, r.Method+" "+r.URL.RequestURI())
	g.mu.Unlock()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == http.MethodGet && (parts[0] == "advisories" || len(parts) >= 4 && parts[0] == "repos" && parts[3] == "releases" && !g.own(parts[1]+"/"+parts[2])):
		g.public(w, r)
	case len(parts) < 4 || parts[0] != "repos":
		g.next.ServeHTTP(w, r)
	case r.Method == http.MethodGet && len(parts) == 5 && parts[3] == "dependabot" && parts[4] == "alerts":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(g.alerts)
	case r.Method == http.MethodGet && len(parts) == 6 && parts[3] == "commits" && parts[5] == "check-runs":
		jsonReply(w, http.StatusOK, map[string]any{"total_count": 0, "check_runs": []any{}})
	case len(parts) == 4 && parts[3] == "pulls" && r.Method == http.MethodGet:
		jsonReply(w, http.StatusOK, g.opened())
	case len(parts) == 4 && parts[3] == "pulls" && r.Method == http.MethodPost:
		g.open(w, r, parts[1]+"/"+parts[2])
	case len(parts) == 5 && parts[3] == "pulls" && r.Method == http.MethodGet:
		if pr, ok := g.pull(parts[4]); ok {
			jsonReply(w, http.StatusOK, pr)
			return
		}
		g.next.ServeHTTP(w, r)
	default:
		g.next.ServeHTTP(w, r)
	}
}

func (g *specGitHub) open(w http.ResponseWriter, r *http.Request, repo string) {
	var in struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Draft bool   `json:"draft"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Title == "" || in.Head == "" || in.Base == "" {
		jsonReply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Validation Failed: title, head and base are required"})
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.number++
	pr := map[string]any{
		"number": g.number, "state": "open", "title": in.Title, "body": in.Body, "draft": in.Draft,
		"html_url": fmt.Sprintf("https://github.com/%s/pull/%d", repo, g.number), "user": map[string]any{"login": "moor-app[bot]"},
		"head": map[string]any{"ref": in.Head}, "base": map[string]any{"ref": in.Base},
	}
	g.pulls = append(g.pulls, pr)
	jsonReply(w, http.StatusCreated, pr)
}

func (g *specGitHub) pull(n string) (map[string]any, bool) {
	num, _ := strconv.Atoi(n)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pr := range g.pulls {
		if pr["number"] == num {
			return pr, true
		}
	}
	return nil, false
}

func (g *specGitHub) opened() []map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]map[string]any{}, g.pulls...)
}

func (g *specGitHub) log() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.calls...)
}

// own is true for the repository the rig serves.
func (g *specGitHub) own(repo string) bool {
	return strings.EqualFold(repo, os.Getenv("MOOR_EVIDENCE_REPO"))
}

// public reads the advisory database or another repository's releases from GitHub, with no credential and nothing
// of the request but its path and query.
func (g *specGitHub) public(w http.ResponseWriter, r *http.Request) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://api.github.com"+r.URL.RequestURI(), nil)
	if err != nil {
		jsonReply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "moor-evidence-rig")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		jsonReply(w, http.StatusBadGateway, map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	for _, h := range []string{"Content-Type", "Link"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, bytes.NewReader(b))
}

func jsonReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
