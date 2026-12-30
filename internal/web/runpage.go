package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// loadRun reads the task and then its rows up to the task's last seq, so the two match: a write that lands
// between the reads has its rows on the stream that the page opens after the last seq it drew.
func (s *server) loadRun(ctx context.Context, id domain.TaskID) (domain.Task, []domain.EventRow, error) {
	t, err := s.deps.Tasks.Load(ctx, id)
	if err != nil {
		return domain.Task{}, nil, fmt.Errorf("load task %s: %w", id, err)
	}
	rows, err := s.eventsAfter(ctx, id, 0)
	if err != nil {
		return domain.Task{}, nil, err
	}
	end := slices.IndexFunc(rows, func(r domain.EventRow) bool { return r.Seq > t.LastSeq })
	if end >= 0 {
		rows = rows[:end]
	}
	return t, rows, nil
}

// runPage serves a task, on the tab its path names, or on the one tabOf picks.
func (s *server) runPage(w http.ResponseWriter, r *http.Request) {
	part := chi.URLParam(r, "part")
	if part != "" && !slices.Contains(partKeys, part) && !slices.Contains(allTabs, part) {
		http.NotFound(w, r)
		return
	}
	t, rows, err := s.loadRun(r.Context(), domain.TaskID(chi.URLParam(r, "id")))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	v := s.runOf(r.Context(), t, rows, r.URL.Query().Get("lockwith"))
	v.Page = s.pageData(r)
	v.AskedBox, v.AskedOutput = r.URL.Query().Get("box"), r.URL.Query().Get("output")
	if to := v.missingTab(part); to != "" {
		http.Redirect(w, r, string(runHref(string(t.ID), to)), http.StatusSeeOther)
		return
	}
	if tab := v.tabOf(part); part == "" || tabKey(part) != partActivity {
		part = tab
	}
	if s.deps.Notify != nil {
		_ = s.deps.Notify.MarkSeen(r.Context(), personOf(r.Context()), t.ID)
	}
	v.Pane = v.paneFor(chi.URLParam(r, "part"))
	render(w, r, http.StatusOK, runPage(v.Page, v, part))
}

// runOf is the Run page of t as it stands: its blocked requests, asks, a note when its machine is offline, and its
// lock, compared with task lockWith when that is set.
func (s *server) runOf(ctx context.Context, t domain.Task, rows []domain.EventRow, lockWith string) runView {
	v := s.run(ctx, t, rows)
	s.markStarts(ctx, &v, t, rows)
	v.Actions.SaveAs = s.deps.TaskSpecs != nil && t.SpecVersion > 0
	if v.Locked = sightOf(ctx).Refusal(t.Repo); v.Locked != "" {
		v.Actions = actionsView{SaveAs: v.Actions.SaveAs}
	}
	v.Blocked = blockedOf(s.blockedList(ctx, t.ID), t, s.orgRules(ctx))
	if t.Runner != "" {
		if m, err := s.deps.Machines.Machine(ctx, t.Runner); err == nil {
			v.Offline = offlineNote(t, m, s.now())
		}
	}
	v.Watch = s.watchPickFor(ctx, domain.RepoScope(t.Repo), string(t.Repo.Path))
	v.ReplacedBy = s.replacedBy(ctx, t, v.replacedRev)
	v.WaitsFor = s.waitsFor(ctx, t)
	v.Tag = waitTag(v.WaitsFor)
	if (t.State == domain.Running || t.HoldsNoSlot()) && v.WaitsFor != nil {
		v.markHeld()
	}
	v.Containers, v.ContainersGone, v.BoxLine = s.containers(ctx, t, rows)
	v.ShellBoxes = domain.BoxStatesOf(rows)
	v.ScreenLocked = watchScreen(sightOf(ctx), t.Repo)
	s.markInBox(ctx, &v, t)
	v.ScreenHand = s.screenHandOf(ctx, rows)
	v.Message = messageOf(t, v)
	if holder, name := s.seatOf(ctx, t.ID); holder != "" {
		v.Message = v.Message.heldBy(holder, personOf(ctx), name)
	}
	v.Asks, v.Lock = s.asks(ctx, t), s.lock(ctx, t, lockWith)
	v.markAsked()
	v.markPrompt()
	v.HeldOuts = s.heldOutsOf(ctx, t, v.Asks)
	v.Try = s.armDetail(ctx, t)
	return v
}

// markInBox names the held Box t works in on its page, and shuts its Box and Screen tabs to all but the Box's owner.
func (s *server) markInBox(ctx context.Context, v *runView, t domain.Task) {
	if b, err := s.taskBox(ctx, t); err == nil && b.Key != "" {
		v.InBox = domain.BoxHolder{Key: b.Key, Name: b.Name, Owner: b.Owner}.Said(s.namesOf(ctx, b.Owner).label(b.Owner))
		v.BoxShut = b.EntersTask(personOf(ctx), t) != nil
	}
}

// replacedBy is the task that replaced t: the one of the same saved task, pull request or repository at rev. It is
// empty when t was not replaced, or when that task cannot be read.
func (s *server) replacedBy(ctx context.Context, t domain.Task, rev domain.Revision) string {
	key, ok := t.Key()
	if !ok || rev == "" {
		return ""
	}
	key.Rev = rev
	newer, err := s.deps.Tasks.ByKey(ctx, key)
	if err != nil {
		return ""
	}
	return string(newer.ID)
}

// containers is the line about t's containers. A store that cannot say whether a newer run exists leaves it out.
func (s *server) containers(ctx context.Context, t domain.Task, rows []domain.EventRow) (line string, gone bool, box string) {
	newer := false
	if t.Ended() {
		var err error
		if newer, err = s.deps.Tasks.HasNewer(ctx, t); err != nil {
			return "", false, ""
		}
	}
	state, _ := domain.BoxStateOf(rows)
	now := s.now()
	return containersLine(t, newer, now, state), t.ContainersGone(now, newer), boxKeptLine(t, newer, now)
}

type jsonWaiting struct {
	Reason string   `json:"reason"`
	Text   string   `json:"text"`
	Tasks  []string `json:"tasks"`
	// Screen is the last lines of a blocked agent's screen, left out for any other wait.
	Screen string `json:"screen,omitempty"`
}

func jsonWaitingOf(v *waitView) *jsonWaiting {
	if v == nil {
		return nil
	}
	return &jsonWaiting{Reason: string(v.Kind), Text: v.Line(), Tasks: append([]string{}, v.Tasks...), Screen: v.Screen}
}

type jsonResultVersion struct {
	N           int       `json:"version"`
	Output      string    `json:"output"`
	EntryURL    string    `json:"entry_url"`
	Line        string    `json:"line"`
	Summary     string    `json:"summary,omitempty"`
	PublishedAt time.Time `json:"published_at"`
	// The withdrawn fields are left out while the version stands.
	WithdrawnAt    *time.Time `json:"withdrawn_at,omitempty"`
	WithdrawnBy    int        `json:"withdrawn_by,omitempty"`
	WithdrawReason string     `json:"withdraw_reason,omitempty"`
}

type jsonEvent struct {
	Source  string          `json:"source"`
	Group   string          `json:"group"`
	Rev     string          `json:"rev"`
	Context json.RawMessage `json:"context,omitempty"`
}

// jsonDetail adds what a spec-started task records beyond a plain one: the spec file, the home commit it was read at,
// the event and the review prompt. Prompt is the filled-in one, as it was sent.
type jsonDetail struct {
	jsonTask
	Prompt       string       `json:"prompt"`
	ReviewPrompt string       `json:"review_prompt,omitempty"`
	SpecFile     string       `json:"spec_file,omitempty"`
	HomeCommit   string       `json:"home_commit,omitempty"`
	Lock         *domain.Lock `json:"lock,omitempty"`
	Event        *jsonEvent   `json:"event,omitempty"`
	Failure      string       `json:"failure"`
	Harness      string       `json:"harness,omitempty"`
	// Repositories are what the task reaches on its forge: what its spec, or its starter, granted, and the commit
	// recorded at its start.
	Repositories []jsonTaskRepo `json:"repositories"`
	Commit       string         `json:"commit"`
	Runner       string         `json:"runner"`
	Run          int64          `json:"run"`
	Gen          int64          `json:"gen"`
	// WaitingFor says what a waiting task waits for, and is left out for any other task.
	WaitingFor *jsonWaiting `json:"waiting_for,omitempty"`
	Containers string       `json:"containers,omitempty"`
	// WarmState is the Set up line on the warm state the Box started from, or why it started cold.
	WarmState string `json:"warm_state,omitempty"`
	// Setup is the setup line's step as the Run page draws it, left out for a task with none.
	Setup *jsonSetup `json:"setup,omitempty"`
}

// jsonSetup is the setup step: state, time, the line and the tail of its output, the newest while it runs.
type jsonSetup struct {
	State    string   `json:"state"`
	Duration string   `json:"duration"`
	Line     string   `json:"line"`
	Output   []string `json:"output"`
}

func setupJSONOf(v runView) *jsonSetup {
	steps := v.partOf(partSetup).Steps
	for _, b := range v.Boxes {
		steps = append(steps, b.Steps...)
	}
	for _, st := range steps {
		if st.Name != setupStepName || len(st.Log) == 0 {
			continue
		}
		return &jsonSetup{State: string(st.Mark), Duration: st.Dur, Line: st.Log[0], Output: append([]string{}, st.Log[1:]...)}
	}
	return nil
}

type jsonTaskRepo struct {
	Repository string               `json:"repository"`
	Actions    []domain.ForgeAction `json:"actions"`
	// PushDefault are the push_default globs that let a push fast-forward the repository's default branch.
	PushDefault []string       `json:"push_default,omitempty"`
	PushRules   []jsonPushRule `json:"push_rules,omitempty"`
	Commit      string         `json:"commit,omitempty"`
	Checkout    *jsonCheckout  `json:"checkout,omitempty"`
}

type jsonPushRule struct {
	Branches []string `json:"branches"`
	Paths    []string `json:"paths,omitempty"`
}

type jsonCheckout struct {
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
	// LeftOut names the submodules the checkout left out, which the task's access does not cover.
	LeftOut string `json:"left_out,omitempty"`
	Failed  string `json:"failed,omitempty"`
}

// jsonRepositoriesOf gives each repository's grant, recorded commit, and how its work tree's checkout went, from the rows.
func jsonRepositoriesOf(t domain.Task, rows []domain.EventRow) []jsonTaskRepo {
	tl := readTimeline(t, rows)
	trees := treeRepos(t)
	out := make([]jsonTaskRepo, len(t.Repos))
	for i, r := range t.Repos {
		out[i] = jsonTaskRepo{Repository: r.Repo.String(), Actions: append([]domain.ForgeAction{}, r.PlainActions()...), PushDefault: slices.Clone(r.DefaultPaths)}
		for _, p := range r.Pushes {
			out[i].PushRules = append(out[i].PushRules, jsonPushRule{Branches: p.Branches, Paths: p.Paths})
		}
		if c, ok := tl.checkouts[t.Layout().Dir(r.Repo)]; ok && slices.Contains(trees, r.Repo) {
			out[i].Checkout = &jsonCheckout{Ref: c.ref, Commit: c.commit, LeftOut: c.leftOut, Failed: c.failed}
		}
		if t.Lock != nil {
			out[i].Commit = string(t.Lock.CommitOf(r.Repo))
		}
	}
	return out
}

func jsonDetailOf(t domain.Task, rows []domain.EventRow, base jsonTask) jsonDetail {
	d := jsonDetail{
		jsonTask: base, Prompt: t.Prompt, ReviewPrompt: t.ReviewPrompt, HomeCommit: string(t.HomeCommit), Lock: t.Lock,
		Failure: t.Failure, Harness: t.Harness, Repositories: jsonRepositoriesOf(t, rows), Commit: string(t.Commit), Runner: string(t.Runner), Run: t.Run, Gen: t.Gen,
	}
	if t.Spec != nil {
		d.SpecFile = t.Spec.File
	}
	if t.Event != nil {
		d.Event = &jsonEvent{Source: string(t.Event.Source), Group: string(t.Event.Group), Rev: string(t.Event.Rev), Context: t.Event.Context}
	}
	return d
}

// taskSnapshot serves GET /api/tasks/{id}: the task, its result versions, its event rows and the last seq. The
// stream then opens with after set to that seq, and nothing falls in the gap.
func (s *server) taskSnapshot(w http.ResponseWriter, r *http.Request) {
	id := domain.TaskID(chi.URLParam(r, "id"))
	t, rows, err := s.loadRun(r.Context(), id)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	versions, err := s.deps.Tasks.Versions(r.Context(), id)
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := struct {
		Task     jsonDetail          `json:"task"`
		Versions []jsonResultVersion `json:"versions"`
		Events   []jsonRow           `json:"events"`
		LastSeq  int64               `json:"last_seq"`
		Blocked  []jsonBlocked       `json:"blocked_requests"`
		Hosts    []jsonBlockedHost   `json:"blocked_hosts"`
	}{
		Task:     jsonDetailOf(t, rows, s.jsonTaskRead(domain.TaskListing{Task: t, Outputs: domain.OutputsOf(rows)}, s.namesOf(r.Context(), t.StartedBy))),
		Versions: resultVersionsOf(versions), Events: make([]jsonRow, len(rows)),
	}
	blocked := s.blockedList(r.Context(), id)
	out.Blocked, out.Hosts = jsonBlockedOf(blocked), jsonBlockedHostsOf(blocked)
	out.Task.Setup = setupJSONOf(buildRun(t, rows, s.now()))
	out.Task.WaitingFor = jsonWaitingOf(s.waitsFor(r.Context(), t))
	out.Task.Containers, _, _ = s.containers(r.Context(), t, rows)
	for i, row := range rows {
		out.Events[i] = jsonRowOf(row)
		out.LastSeq = row.Seq
		var n domain.NoteData
		if row.Kind == domain.KindNote && json.Unmarshal(row.Data, &n) == nil {
			if phase, detail := domain.NotePhase(n.Text); phase == domain.PhaseWarm {
				out.Task.WarmState = detail
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func resultVersionsOf(vs []domain.ResultVersion) []jsonResultVersion {
	out := make([]jsonResultVersion, len(vs))
	for i, v := range vs {
		out[i] = jsonResultVersion{
			N: v.N, Output: v.Output, EntryURL: v.EntryURL, Line: v.Line, Summary: v.Summary, PublishedAt: v.PublishedAt,
			WithdrawnBy: v.WithdrawnBy, WithdrawReason: v.WithdrawReason,
		}
		if v.WithdrawnBy != 0 {
			out[i].WithdrawnAt = &vs[i].WithdrawnAt
		}
	}
	return out
}
