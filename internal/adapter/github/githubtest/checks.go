package githubtest

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

type CheckRun struct {
	ID         int64
	Repo       string
	HeadSHA    string
	Name       string
	ExternalID string
	Status     string
	Conclusion string
	Title      string
	DetailsURL string
}

// DenyChecks makes every request about check runs answer 403, as GitHub does for an App without checks: write.
func (f *Fake) DenyChecks(deny bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.denyChecks = deny
}

// Hold keeps one request open: Reached closes when it arrives, and it is answered after Release.
type Hold struct {
	Reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *Hold) Release() { h.once.Do(func() { close(h.release) }) }

// HoldCheckCreate holds the next check run create, and serves other requests meanwhile.
func (f *Fake) HoldCheckCreate() *Hold {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holdCreate = &Hold{Reached: make(chan struct{}), release: make(chan struct{})}
	return f.holdCreate
}

func (f *Fake) waitIfHeld(r *http.Request) {
	f.mu.Lock()
	h := f.holdCreate
	if h == nil || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/check-runs") {
		f.mu.Unlock()
		return
	}
	f.holdCreate = nil
	f.mu.Unlock()
	close(h.Reached)
	<-h.release
}

func (f *Fake) CheckRuns() []CheckRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]CheckRun(nil), f.checks...)
}

func (f *Fake) checkRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) bool {
	create := r.Method == http.MethodPost && len(rest) == 1 && rest[0] == "check-runs"
	update := r.Method == http.MethodPatch && len(rest) == 2 && rest[0] == "check-runs"
	list := r.Method == http.MethodGet && len(rest) == 3 && rest[0] == "commits" && rest[2] == "check-runs"
	if !create && !update && !list {
		return false
	}
	if f.denyChecks {
		reply(w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
		return true
	}
	switch {
	case create:
		f.createCheck(w, r, repo)
	case update:
		id, _ := strconv.ParseInt(rest[1], 10, 64)
		f.updateCheck(w, r, id)
	default:
		f.listChecks(w, r, repo, rest[1])
	}
	return true
}

type checkIn struct {
	Name       string `json:"name"`
	HeadSHA    string `json:"head_sha"`
	ExternalID string `json:"external_id"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	DetailsURL string `json:"details_url"`
	Output     *struct {
		Title string `json:"title"`
	} `json:"output"`
}

func (f *Fake) createCheck(w http.ResponseWriter, r *http.Request, repo string) {
	var in checkIn
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	f.nextID++
	run := CheckRun{ID: f.nextID, Repo: repo, HeadSHA: in.HeadSHA, Name: in.Name, ExternalID: in.ExternalID}
	run.apply(in)
	f.checks = append(f.checks, run)
	reply(w, http.StatusCreated, run.json())
}

func (f *Fake) updateCheck(w http.ResponseWriter, r *http.Request, id int64) {
	var in checkIn
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	for i := range f.checks {
		if f.checks[i].ID == id {
			f.checks[i].apply(in)
			reply(w, http.StatusOK, f.checks[i].json())
			return
		}
	}
	reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func (f *Fake) listChecks(w http.ResponseWriter, r *http.Request, repo, sha string) {
	name := r.URL.Query().Get("check_name")
	runs := []map[string]any{}
	for _, c := range f.checks {
		if strings.EqualFold(c.Repo, repo) && c.HeadSHA == sha && (name == "" || c.Name == name) {
			runs = append(runs, c.json())
		}
	}
	reply(w, http.StatusOK, map[string]any{"total_count": len(runs), "check_runs": runs})
}

func (c *CheckRun) apply(in checkIn) {
	if in.Name != "" {
		c.Name = in.Name
	}
	c.Status, c.Conclusion, c.DetailsURL = in.Status, in.Conclusion, in.DetailsURL
	if in.Conclusion != "" {
		c.Status = "completed"
	}
	if in.Output != nil {
		c.Title = in.Output.Title
	}
}

func (c CheckRun) json() map[string]any {
	return map[string]any{"id": c.ID, "name": c.Name, "head_sha": c.HeadSHA, "external_id": c.ExternalID, "status": c.Status, "conclusion": c.Conclusion, "details_url": c.DetailsURL}
}
