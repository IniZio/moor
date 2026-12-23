package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// HomeTries starts a Try at a home ref and reads one back with what its tasks spent.
type HomeTries interface {
	StartTry(ctx context.Context, in domain.TryStart, by domain.Person, sight domain.Sight) (domain.TryID, error)
	LoadTry(ctx context.Context, id domain.TryID) (domain.HomeTry, error)
	Usages(ctx context.Context, ids []domain.TaskID) (map[domain.TaskID]domain.Usage, error)
	// TasksOfArm lists the tasks of the arm run, oldest first; StateRows lists the state rows of each of ids.
	TasksOfArm(ctx context.Context, armRun domain.TaskID) ([]domain.Task, error)
	StateRows(ctx context.Context, ids []domain.TaskID) (map[domain.TaskID][]domain.EventRow, error)
	// ArmMade is what the arm run made, in every repository of its copies and in the proposals of all its tasks.
	ArmMade(ctx context.Context, armRun domain.TaskID) (domain.ArmMade, error)
}

// Experiments reads the newest tasks whose lock records an arm of a settings experiment.
type Experiments interface {
	ExperimentTasks(ctx context.Context, name string, limit int) ([]domain.TryTask, error)
}

// experimentRuns is how many of an experiment's newest tasks its compare reads.
const experimentRuns = 200

func (s *server) tryRoutes(r chi.Router) {
	if s.deps.Proxies != nil {
		r.With(s.onTask(seeTask)).Get("/tasks/{id}/shadow/pulls/{n}", s.shadowPullPage)
		r.Get("/tasks/{id}/shadow/{owner}/{name}/pulls/{n}", s.shadowRepoPullPage)
	}
	if s.deps.HomeTries == nil {
		return
	}
	r.Post("/api/tries", s.startTry)
	r.Get("/api/tries/{id}", s.getTry)
	r.Get("/tries/{id}", s.tryPage)
	if s.deps.TaskSpecs != nil {
		r.With(peopleOnly).Post("/api/tries/{id}/save", s.saveTryDraft)
	}
	if s.deps.Experiments != nil {
		r.Get("/api/experiments/{name}", s.getExperiment)
	}
}

// getExperiment is the compare table of an experiment: a row per task the person sees, newest first, and each arm
// summed. A name no lock records gives no rows.
func (s *server) getExperiment(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	tasks, err := s.deps.Experiments.ExperimentTasks(r.Context(), name, experimentRuns)
	var rows []domain.TryRow
	if err == nil {
		rows, err = s.tryRows(r.Context(), domain.HomeTry{Tasks: tasks})
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"experiment": name, "arms": domain.ArmSums(rows), "rows": jsonTryRows(rows)})
}

func (s *server) startTry(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	var in struct {
		Spec        string   `json:"spec"`
		Cases       []string `json:"cases"`
		HomeRef     string   `json:"home_ref"`
		BaseRef     string   `json:"base_ref"`
		SpecText    string   `json:"spec_text"`
		SpecVersion int      `json:"spec_version"`
		BaseVersion int      `json:"base_version"`
		Runs        int      `json:"runs"`
		// Inputs are the saved task's inputs by name, given to both arms.
		Inputs map[string]string `json:"inputs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "the body is not the JSON of a Try: spec, cases, runs, and home_ref and base_ref or spec_text or spec_version and base_version", http.StatusBadRequest)
		return
	}
	start, err := tryStartOf(in.Spec, in.Cases, domain.TryFields{HomeRef: in.HomeRef, BaseRef: in.BaseRef, SpecText: in.SpecText, SpecVersion: in.SpecVersion, BaseVersion: in.BaseVersion}, in.Runs, in.Inputs)
	if err != nil {
		s.tryRefused(w, r, err)
		return
	}
	s.startTryOf(w, r, start)
}

// tryStartOf reads the fields a Try's page form and its MCP tool take into the Try to start, with no key. Runs left
// out is one.
func tryStartOf(spec string, cases []string, fields domain.TryFields, runs int, inputs map[string]string) (domain.TryStart, error) {
	change, err := fields.Change()
	if err != nil {
		return domain.TryStart{}, fmt.Errorf("read the Try: %w", err)
	}
	return domain.TryStart{Spec: spec, Cases: cases, Change: change, N: max(runs, 1), Inputs: inputs}, nil
}

// startTryOf starts the Try and answers with where to read it, or why it did not start.
func (s *server) startTryOf(w http.ResponseWriter, r *http.Request, in domain.TryStart) {
	ctx := r.Context()
	id, err := s.deps.HomeTries.StartTry(ctx, in, personOf(ctx), sightOf(ctx))
	if id == 0 {
		if !inputsRefused(w, r, err, tryInputs, in.Inputs) {
			s.tryRefused(w, r, err)
		}
		return
	}
	n := strconv.FormatInt(int64(id), 10)
	if isHTMX(r) {
		w.Header().Set("HX-Trigger", "task-started")
		render(w, r, http.StatusOK, specTried(n, "Started Try #"+n+". Nothing is saved."))
		return
	}
	out := map[string]any{"id": id, "url": "/tries/" + n}
	if err != nil {
		out["failed"] = err.Error()
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *server) tryRefused(w http.ResponseWriter, r *http.Request, err error) {
	if refuseMissingKey(w, r, err) {
		return
	}
	if msg, status := tryRefusal(err); status != 0 {
		refusal(w, r, status, msg)
		return
	}
	serverError(w, r, err)
}

// tryRefusal is why a Try did not start and the status that says so, 0 for an error that is the portal's own.
func tryRefusal(err error) (string, int) {
	if msg, status := runRefusal(err); status != 0 {
		return msg, status
	}
	var bad *domain.BadTryError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &bad):
		return "The Try cannot start: " + bad.Why + ".", http.StatusUnprocessableEntity
	case errors.As(err, &invalid):
		return "The candidate is not a saved task yet: " + problemLines(invalid.Problems), http.StatusUnprocessableEntity
	}
	return "", 0
}

// loadTry reads the Try in the path and the rows of the tasks the person sees, false once it has answered.
func (s *server) loadTry(w http.ResponseWriter, r *http.Request) (domain.HomeTry, []domain.TryRow, bool) {
	n, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return domain.HomeTry{}, nil, false
	}
	t, err := s.deps.HomeTries.LoadTry(r.Context(), domain.TryID(n))
	if errors.Is(err, domain.ErrNotFound) {
		s.notFound(w, r)
		return t, nil, false
	}
	var rows []domain.TryRow
	if err == nil {
		rows, err = s.tryRows(r.Context(), t)
	}
	if err != nil {
		serverError(w, r, err)
		return t, nil, false
	}
	return t, rows, true
}

// tryRows reads each task of the Try the person sees into its row, grouped by case in the order the cases ran. A row
// sums over the tasks of its arm, the tasks that its first task started included.
func (s *server) tryRows(ctx context.Context, t domain.HomeTry) ([]domain.TryRow, error) {
	reads, err := s.readArms(ctx, t)
	if err != nil {
		return nil, err
	}
	var rows []domain.TryRow
	for _, tt := range t.Tasks {
		row, seen, err := s.tryRow(ctx, tt, reads)
		if err != nil {
			return nil, err
		}
		if seen {
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b domain.TryRow) int {
		return slices.Index(t.Cases, a.Case) - slices.Index(t.Cases, b.Case)
	})
	return rows, nil
}

// tryRow reads one arm's row, false for an arm whose first task is on a repository the person does not see. Its verdict,
// results, lock and model are the first task's; its steps, tokens, asks, refusals and minutes sum over the arm's tasks.
func (s *server) tryRow(ctx context.Context, tt domain.TryTask, reads armReads) (domain.TryRow, bool, error) {
	row := domain.TryRow{TryTask: tt, Minutes: -1}
	t, err := s.deps.Tasks.Load(ctx, tt.Task)
	if err != nil || !sightOf(ctx).Sees(t.Repo) {
		return row, false, wrapRead("task", tt.Task, err)
	}
	arm := reads.arms[tt.Task]
	if len(arm) == 0 {
		arm = []domain.Task{t}
	}
	row.Tasks = len(arm)
	if row.Made, err = s.armMade(ctx, t); err != nil {
		return row, false, err
	}
	row.Lock = t.Lock
	row.Usage = sumUsage(arm, t.ID, reads.usage)
	versions, err := s.deps.Tasks.Versions(ctx, t.ID)
	if err != nil {
		return row, false, wrapRead("results", t.ID, err)
	}
	standing, _ := domain.StandingVersion(versions)
	row.Verdict = domain.Verdict(t.State, standing.Line)
	words, err := s.deps.Results.ResultWords(ctx, t.ID)
	if err != nil {
		return row, false, wrapRead("result words", t.ID, err)
	}
	row.Results = domain.CaseRows(standing.Summary, words)
	if row.Asks, row.Refusals, err = s.armAsksAndRefusals(ctx, arm); err != nil {
		return row, false, err
	}
	row.Minutes = armMinutes(arm, reads.states)
	return row, true, nil
}

// armAsksAndRefusals adds the asks and the refused requests of the tasks of an arm.
func (s *server) armAsksAndRefusals(ctx context.Context, arm []domain.Task) (asks, refusals int, err error) {
	for _, a := range arm {
		n, err := s.askCount(ctx, a.ID)
		if err != nil {
			return 0, 0, err
		}
		m, err := s.refusalCount(ctx, a.ID)
		if err != nil {
			return 0, 0, err
		}
		asks, refusals = asks+n, refusals+m
	}
	return asks, refusals, nil
}

func wrapRead(what string, id domain.TaskID, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s of %s: %w", what, id, err)
}

func (s *server) askCount(ctx context.Context, id domain.TaskID) (int, error) {
	if s.deps.Asks == nil {
		return 0, nil
	}
	asks, err := s.deps.Asks.List(ctx, id)
	return len(asks), wrapRead("asks", id, err)
}

func (s *server) refusalCount(ctx context.Context, id domain.TaskID) (int, error) {
	if s.deps.Blocked == nil {
		return 0, nil
	}
	blocked, err := s.deps.Blocked.BlockedRequests(ctx, id)
	n := 0
	for _, b := range blocked {
		n += b.Count
	}
	return n, wrapRead("refused requests", id, err)
}

type jsonTryRow struct {
	Case     string   `json:"case"`
	Arm      string   `json:"arm"`
	Task     string   `json:"task"`
	Verdict  string   `json:"verdict"`
	Steps    *int     `json:"steps"`
	Tokens   *int64   `json:"tokens"`
	Model    string   `json:"model,omitempty"`
	Minutes  *float64 `json:"minutes"`
	Asks     int      `json:"asks"`
	Refusals int      `json:"refusals"`
	// Tasks is how many tasks the arm ran: its first task and every task started inside it.
	Tasks int `json:"tasks"`
	// Commits, PullRequests and Proposals are what the arm made on its copies, null for a row that no Try measured.
	Commits      *int `json:"commits"`
	PullRequests *int `json:"pull_requests"`
	Proposals    *int `json:"proposals"`
}

func (s *server) getTry(w http.ResponseWriter, r *http.Request) {
	t, rows, ok := s.loadTry(w, r)
	if !ok {
		return
	}
	out := map[string]any{
		"id": t.ID, "spec": t.Spec, "runs": t.N, "started_by": t.By, "created_at": t.Created, "delta": domain.TryDelta(rows), "rows": jsonTryRows(rows),
	}
	if agree := domain.TryAgreements(rows); len(agree) > 0 {
		out["agreement"] = agree
	}
	maps.Copy(out, changeJSON(t.Change))
	writeJSON(w, http.StatusOK, out)
}

func jsonTryRows(rows []domain.TryRow) []jsonTryRow {
	out := make([]jsonTryRow, len(rows))
	for i, row := range rows {
		j := jsonTryRow{Case: row.Case, Arm: string(row.Arm), Task: string(row.Task), Verdict: row.Verdict, Asks: row.Asks, Refusals: row.Refusals, Tasks: row.Tasks}
		if u := row.Usage; u != nil {
			j.Steps, j.Tokens, j.Model = &u.Steps, &u.Tokens, u.Model
		}
		if row.Minutes >= 0 {
			m := row.Minutes
			j.Minutes = &m
		}
		if made := row.Made; made != nil {
			commits, pulls, proposals := made.Commits(), made.Pulls(), len(made.Proposals)
			j.Commits, j.PullRequests, j.Proposals = &commits, &pulls, &proposals
		}
		out[i] = j
	}
	return out
}

// compareView is the compare page: the Try's head, what its arms differ in (Kind, home or spec, with each arm's ref or
// version, and for a spec the change of the candidate over the baseline), its delta line and a row per task, the case
// named on its first.
type compareView struct {
	ID, Spec, Kind, Cand, Base, Delta, Note string
	Diff                                    []domain.DiffLine
	// SaveAs is the version a person may save a draft candidate as, SavedAs the version it was saved as; 0 for none.
	SaveAs, SavedAs int
	// Starts names each part of the arms' start records that they did not share, none when they match.
	Starts []string
	Ended  bool
	// Made says some row's task made a branch or a pull request on its shadow forge.
	Made bool
	// After is the short commit of the merge a held-out run judged, empty for any other Try; Task is the task whose
	// change it merged, Lost says the run lost.
	After string
	Task  compareTask
	Lost  bool
	Rows  []compareRow
	Agree []agreeView
}

// agreeView is one group's report: its totals line, the runs with no cases and a row for each case id that differed.
type agreeView struct {
	Title, Totals string
	Silent        []agreeWord
	Rows          []agreeRow
}

// agreeRow is a case id with its result word in each run, in run order; a run without the id has no Href.
type agreeRow struct {
	Case  string
	Words []agreeWord
}

type agreeWord struct{ Word, Href string }

type compareTask struct{ ID, Title string }

type compareRow struct {
	Case, Arm, Verdict, Steps, Tokens, Min string
	Asks, Refusals                         int
	Failed                                 bool
	Href, Task                             string
	// Counts are what the row's arm ran and made, in the order of the columns: tasks, commits, pull requests, proposals.
	Counts []compareCount
	// Made is what the row's task would have created on the forge, kept by its shadow.
	Made domain.ShadowMade
}

func (s *server) tryPage(w http.ResponseWriter, r *http.Request) {
	t, rows, ok := s.loadTry(w, r)
	if !ok {
		return
	}
	v := compareView{ID: strconv.FormatInt(int64(t.ID), 10), Spec: t.Spec, Delta: domain.TryDelta(rows)}
	s.armsHead(r.Context(), t, &v)
	v.Note = fmt.Sprintf("Each case ran %s per arm, in one batch. Tokens leave out prompt-cache reads. Minutes start when a machine took the task.", plural(t.N, "time"))
	v.Rows, v.Ended = compareRowsOf(rows)
	v.Agree = agreeViewsOf(domain.TryAgreements(rows))
	v.Starts = startNotes(rows)
	v.Made = s.shadowMade(r.Context(), v.Rows)
	s.heldOutHead(r.Context(), t.ID, &v)
	if everyMeasured(rows) {
		v.Note += reachedNothing
	}
	render(w, r, http.StatusOK, comparePage(s.pageData(r), v))
}

// startNotes says in a line each part of the arms' start records that they did not share, as a person weighing the
// arms' results would want to know it. Settings and images are read as each arm starts, so the arms can differ in them.
func startNotes(rows []domain.TryRow) []string {
	var out []string
	for _, d := range domain.StartDiffs(rows) {
		what := d.What
		if what == "settings" {
			what = "settings version"
		}
		out = append(out, fmt.Sprintf("The arms did not start on the same %s, %s for the candidate and %s for the baseline.", what, d.Cand, d.Base))
	}
	return out
}

// heldOutHead retitles the page of a Try that a home merge started, and leaves any other Try as it is.
func (s *server) heldOutHead(ctx context.Context, id domain.TryID, v *compareView) {
	if s.deps.HeldOuts == nil {
		return
	}
	run, ok, err := s.deps.HeldOuts.HeldOutOfTry(ctx, id)
	if err != nil || !ok || run.Spec != nil {
		return
	}
	v.After, v.Lost = run.To.Short(), run.Verdict == domain.HeldOutLost
	// The mock names a home as main at its short commit; a Try's refs here are full commits.
	v.Cand, v.Base = "main@"+domain.Commit(v.Cand).Short(), "main@"+domain.Commit(v.Base).Short()
	v.Note = "Ran in the background after the merge, on cases this change was not born from. Each case ran once per arm; the two locks differ only in home."
	if t, err := s.deps.Tasks.Load(ctx, run.Task); err == nil && run.Task != "" && sightOf(ctx).Sees(t.Repo) {
		v.Task = compareTask{ID: string(t.ID), Title: taskTitle(t)}
	}
}

// compareRowsOf draws the rows, the case named on its first, and says whether every task ended.
func compareRowsOf(rows []domain.TryRow) ([]compareRow, bool) {
	out, ended := make([]compareRow, len(rows)), true
	for i, row := range rows {
		c := compareRow{Arm: string(row.Arm), Verdict: row.Verdict, Steps: "-", Tokens: "-", Min: "-", Asks: row.Asks, Refusals: row.Refusals, Href: "/tasks/" + string(row.Task), Task: string(row.Task), Counts: countsOf(row)}
		if i == 0 || rows[i-1].Case != row.Case {
			c.Case = row.Case
		}
		if u := row.Usage; u != nil {
			c.Steps, c.Tokens = strconv.Itoa(u.Steps), tokenCount(u.Tokens)
		}
		if row.Minutes >= 0 {
			c.Min = strconv.FormatFloat(row.Minutes, 'f', 1, 64)
		}
		ended = ended && row.Minutes >= 0
		c.Failed = row.Verdict != "pass" && row.Minutes >= 0
		out[i] = c
	}
	return out, ended
}

func agreeViewsOf(agree []domain.TryAgreement) []agreeView {
	out := make([]agreeView, len(agree))
	for i, a := range agree {
		v := agreeView{Title: a.Input + " · " + a.Arm, Totals: a.Totals()}
		for _, id := range a.Silent {
			v.Silent = append(v.Silent, agreeWord{Word: "task " + string(id), Href: "/tasks/" + string(id)})
		}
		for _, d := range a.Differ {
			v.Rows = append(v.Rows, agreeRowOf(d, a.Runs))
		}
		out[i] = v
	}
	return out
}

func agreeRowOf(d domain.CaseWords, runs []domain.TaskID) agreeRow {
	row := agreeRow{Case: d.Case, Words: make([]agreeWord, len(d.Words))}
	for j, w := range d.Words {
		row.Words[j] = agreeWord{Word: "-"}
		if w != "" {
			row.Words[j] = agreeWord{Word: w, Href: "/tasks/" + string(runs[j])}
		}
	}
	return row
}

func tokenCount(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 1_000_000:
		return strconv.FormatInt((n+500)/1000, 10) + "k"
	}
	return strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64) + "M"
}
