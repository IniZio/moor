package web

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// maxPageRuns bounds the runs the saved task page reads a report for: each is a read of its result versions.
const maxPageRuns = 30

type hostView struct{ Host, What string }

type savedResult struct{ Word, Outcome, Glyph, Tone string }

type versionRow struct {
	Version, Who, When, Note string
	Current                  bool
}

// savedPageView is the saved task page: a head of its facts and three tabs, the runs, the prompt and the versions.
type savedPageView struct {
	Page                page
	Slug, Name, Version string
	// VersionN is the version the page was read at: the base a delete names. CanDelete is false for a service token,
	// which only reads.
	VersionN  int
	CanDelete bool
	Tab       string
	// Stamp is the state of the task table the Runs tab was read from, which the stream tells changes against; empty
	// on the other tabs.
	Stamp         string
	Starts        startsView
	RunsOn, Agent string
	AgentDefault  bool
	// Model is the model the saved task names, empty for the agent's own choice.
	Model string
	// AgentKey says whose agent key the saved task's runs use, empty when its agent needs none.
	AgentKey            string
	RunsOnTitle         string
	Access, Next, Saved string
	EditHref            string
	// Pause is who paused the saved task and when, empty while it is not paused. PauseHref pauses or resumes it, empty
	// for a saved task that starts only by hand.
	Pause, PauseHref    string
	Run                 *specEntry
	Menu                repoMenu
	RunCount, VersionsN int
	Groups              []runGroup
	Width               int
	Grid                caseGrid
	Typical             string
	TypicalOf           int
	Never               bool
	Prompt              []string
	StartsDetail        []string
	RunsOnFull          []string
	Hosts               []hostView
	MayDo, SelfCheck    string
	Results             []savedResult
	Versions            []versionRow
}

func (v savedPageView) href(tab string) string {
	if tab == "runs" {
		return "/saved/" + v.Slug
	}
	return "/saved/" + v.Slug + "?tab=" + tab
}

func (s *server) savedTaskPage(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cur, err := s.deps.TaskSpecs.Current(ctx, file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	if cur.N == 0 {
		s.notFound(w, r)
		return
	}
	spec, err := s.deps.TaskSpecs.Check(cur.Text)
	if err != nil {
		// A document that does not parse has no page to read: the editor says what is wrong with it.
		http.Redirect(w, r, "/task-specs/"+slug, http.StatusSeeOther)
		return
	}
	entries, err := s.deps.TaskSpecs.History(ctx, file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	tab := r.URL.Query().Get("tab")
	if tab != "prompt" && tab != "versions" {
		tab = "runs"
	}
	v := s.savedPageOf(ctx, slug, cur, spec, entries)
	v.Page, v.Tab = s.pageData(r), tab
	v.CanDelete = personOf(ctx).Kind() != domain.PersonService
	if v.Run != nil {
		v.Run.EditHref = v.EditHref
		v.Menu.Open = r.URL.Query().Get("run") == "1"
	}
	if err := s.fillPage(ctx, &v, file, spec, tab == "runs"); err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, savedTaskPage(v))
}

func (s *server) savedPageOf(ctx context.Context, slug string, cur domain.SettingsVersion, spec domain.TaskSpec, entries []domain.SettingsEntry) savedPageView {
	v := savedPageView{Slug: slug, Name: string(spec.Name), Version: "v" + fmt.Sprint(cur.N), VersionN: cur.N, EditHref: "/task-specs/" + slug, VersionsN: len(entries)}
	v.Starts = s.startsShort(spec)
	v.StartsDetail = s.startsDetail(spec)
	v.RunsOn, _ = repoNames(spec.Repositories)
	v.RunsOnFull = paths(spec.Repositories)
	v.RunsOnTitle = strings.Join(v.RunsOnFull, ", ")
	if len(v.RunsOnFull) == 0 {
		v.RunsOnFull = []string{"every repository"}
	}
	v.Agent, v.AgentDefault = s.agentOf(ctx, spec)
	v.Model = spec.Model
	v.AgentKey = s.savedKeyNote(ctx, v.Agent, v.Starts)
	v.Next = s.nextStart(spec)
	v.Access, v.MayDo = accessOf(spec)
	for _, h := range spec.Hosts {
		v.Hosts = append(v.Hosts, hostView{Host: h.Host.String(), What: hostWhat(h.Allow)})
	}
	for _, p := range strings.Split(strings.TrimSpace(spec.Prompt), "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			v.Prompt = append(v.Prompt, p)
		}
	}
	v.SelfCheck = strings.TrimSpace(spec.ReviewPrompt)
	for _, w := range spec.Words() {
		v.Results = append(v.Results, savedResult{Word: w.Word, Outcome: string(w.Outcome), Glyph: outcomeGlyph(w.Outcome), Tone: outcomeTone(w.Outcome)})
	}
	names := s.savers(ctx, entries)
	for i, e := range entries {
		v.Versions = append(v.Versions, versionRow{
			Version: fmt.Sprintf("v%d", e.N), Who: names.label(e.SavedBy), When: e.SavedAt.Format("2 Jan"), Note: e.Note, Current: i == 0,
		})
	}
	if len(entries) > 0 {
		v.Saved = names.label(entries[0].SavedBy) + ", " + entries[0].SavedAt.Format("2 Jan")
	}
	if run, menu := s.savedRun(ctx, cur); run != nil {
		v.Run, v.Menu = run, menu
	}
	return v
}

// fillPage reads what the page shows beyond the saved task's text: its pause and its runs.
func (s *server) fillPage(ctx context.Context, v *savedPageView, file string, spec domain.TaskSpec, runs bool) error {
	if err := s.fillPause(ctx, v, file, spec); err != nil {
		return err
	}
	return s.fillRuns(ctx, v, spec, runs)
}

// fillPause reads whether the saved task is paused, and offers Pause or Resume when a schedule or a pull request starts it.
func (s *server) fillPause(ctx context.Context, v *savedPageView, file string, spec domain.TaskSpec) error {
	if s.deps.Pauses == nil {
		return nil
	}
	p, err := s.deps.Pauses.TaskSpecPause(ctx, file)
	if err != nil {
		return fmt.Errorf("pause of %s: %w", file, err)
	}
	if p != nil {
		v.Pause = s.pauseLine(ctx, p)
	}
	switch {
	case p != nil:
		v.PauseHref = taskSpecURL(v.Slug) + "/resume"
	case startsByItself(spec):
		v.PauseHref = taskSpecURL(v.Slug) + "/pause"
	}
	return nil
}

// fillRuns reads the saved task's runs: the count for the tab, and on the Runs tab the newest few with the cases each
// reported. It costs one read of the task list and one of the result versions of each run shown.
func (s *server) fillRuns(ctx context.Context, v *savedPageView, spec domain.TaskSpec, show bool) error {
	if s.deps.Tasks == nil {
		return nil
	}
	limit := 1
	if show {
		limit = maxPageRuns
	}
	var err error
	if show {
		if v.Stamp, err = s.taskStampOf(ctx); err != nil {
			return err
		}
	}
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{Spec: spec.Name, Limit: limit, Sight: sightOf(ctx)})
	if err != nil {
		return fmt.Errorf("runs of %s: %w", spec.Name, err)
	}
	v.RunCount, v.Never = list.Total, list.Total == 0
	if !show || v.Never {
		return nil
	}
	words := spec.Words()
	var tasks []domain.Task
	in := make([]runInput, len(list.Items))
	for i, l := range list.Items {
		in[i] = s.runOfListing(ctx, l, spec)
		tasks = append(tasks, l.Task)
	}
	v.Groups, v.Width = groupRuns(in, words, s.now())
	if len(v.Groups) > 0 {
		v.Grid = acrossChecks(v.Groups[0], words)
	}
	v.Typical, v.TypicalOf = typicalTook(tasks)
	return nil
}

// runOfListing reads one run: its task and, when it published a page, the case rows of its standing result.
func (s *server) runOfListing(ctx context.Context, l domain.TaskListing, spec domain.TaskSpec) runInput {
	in := runInput{Task: l.Task, Gist: l.Result}
	if l.Page > 0 {
		versions, err := s.deps.Tasks.Versions(ctx, l.Task.ID)
		if err != nil {
			slog.WarnContext(ctx, "results of a run on the saved task page", "task", l.Task.ID, "err", err)
		} else if table, ok := spec.StandingCases(versions); ok {
			in.Rows = table.CaseRows()
		}
	}
	in.Text, _ = s.readEvent(l.Task)
	return in
}

// startsDetail lists each way a saved task starts, in the page's long words.
func (s *server) startsDetail(spec domain.TaskSpec) []string {
	var out []string
	for _, w := range s.startsWhen(spec) {
		out = append(out, strings.ToUpper(w[:1])+w[1:])
	}
	if len(out) == 0 {
		return []string{"By hand, from Run"}
	}
	return append(out, "Or by hand, from Run")
}

var forgeWords = map[domain.ForgeAction][2]string{
	domain.ForgeRead:        {"read", "read the repository and its pull requests"},
	domain.ForgePush:        {"push", "push a branch"},
	domain.ForgePullRequest: {"open a pull request", "open pull requests"},
	domain.ForgeComment:     {"comment", "comment on a pull request"},
	domain.ForgeReview:      {"review", "review pull requests"},
	domain.ForgeLabel:       {"label", "label pull requests"},
	domain.ForgeAlerts:      {"alerts", "read Dependabot alerts"},
}

// accessOf says what a saved task may reach: a short line for the head, "2 hosts · read, comment", and a sentence of what
// its forge token may do.
func accessOf(spec domain.TaskSpec) (short, mayDo string) {
	short1, long := forgeActions(spec)
	var parts []string
	switch n := len(spec.Hosts); n {
	case 0:
	case 1:
		parts = append(parts, "1 host")
	default:
		parts = append(parts, fmt.Sprintf("%d hosts", n))
	}
	if len(short1) > 0 {
		parts = append(parts, strings.Join(short1, ", "))
	}
	short = strings.Join(parts, " · ")
	if short == "" {
		short = "None beyond the repository"
	}
	mayDo = "Gets no GitHub token."
	if len(long) > 0 {
		mayDo = "May " + strings.Join(long, ", ") + "."
	}
	return short, mayDo
}

// forgeActions lists what a spec's forge grants may do, each action once, in short words and in long ones.
func forgeActions(spec domain.TaskSpec) (short, long []string) {
	for _, g := range spec.Forge {
		for _, a := range g.Actions {
			w, known := forgeWords[a]
			if !known {
				w = [2]string{string(a), string(a)}
			}
			short, long = addWords(short, long, w)
		}
		for _, r := range g.Pushes {
			short, long = addWords(short, long, [2]string{"push to " + r.String(), "push to " + r.String()})
		}
	}
	return short, long
}

func addWords(short, long []string, w [2]string) ([]string, []string) {
	if slices.Contains(short, w[0]) {
		return short, long
	}
	return append(short, w[0]), append(long, w[1])
}

// hostWhat says what a task may ask of a host, one entry at a time as "GET and HEAD, any path", or reads when it lists
// none.
func hostWhat(allow []domain.Entry) string {
	if len(allow) == 0 {
		return "read"
	}
	parts := make([]string, len(allow))
	for i, e := range allow {
		parts[i] = methodWords(e.Methods) + ", " + pathWords(e.Path)
	}
	return strings.Join(parts, "; ")
}

// methodWords lists methods as "GET", "GET and HEAD" or "GET, POST and PUT", and no methods as any.
func methodWords(methods []domain.Method) string {
	names := make([]string, len(methods))
	for i, m := range methods {
		names[i] = string(m)
	}
	switch len(names) {
	case 0:
		return "any method"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// pathWords words a path glob: ** alone is any path, a path ending in /** is everything under it, and any other path
// stays as written.
func pathWords(p string) string {
	switch {
	case p == "" || p == "/**" || p == "**" || p == "/":
		return "any path"
	case strings.HasSuffix(p, "/**") && !strings.Contains(strings.TrimSuffix(p, "/**"), "*"):
		return "under " + strings.TrimSuffix(p, "/**")
	}
	return p
}

func stripLabel(r runRow) string {
	parts := make([]string, len(r.Strip))
	for i, m := range r.Strip {
		parts[i] = m.Case + " " + cmp.Or(m.Word, "not in this check")
	}
	return strings.Join(parts, ", ")
}

// startsPhrase finishes "It starts ...": on pull requests, on Mon 09:00, or by hand.
func startsPhrase(s startsView) string {
	if s.Glyph == "hand" {
		return "by hand"
	}
	return "on " + s.Text
}

func versionsLine(v savedPageView) string {
	if len(v.Versions) == 0 {
		return "No versions"
	}
	return fmt.Sprintf("%d versions · latest saved %s by %s", v.VersionsN, v.Versions[0].When, v.Versions[0].Who)
}

// savedTabAttrs marks the tab of the page that is open.
func savedTabAttrs(current bool) templ.Attributes {
	if !current {
		return nil
	}
	return templ.Attributes{"aria-current": "page", "aria-selected": "true"}
}

// agentOf names the agent a saved task runs: its own, else the settings' default, and then it says it is the default.
// When the settings cannot be read it says only that the default agent runs it.
func (s *server) agentOf(ctx context.Context, spec domain.TaskSpec) (name string, isDefault bool) {
	def, known := "", false
	if spec.Harness == "" && s.deps.Settings != nil {
		if doc, err := s.deps.Settings.Newest(ctx); err == nil {
			def, known = cmp.Or(doc.Harness, domain.DefaultHarness), true
		}
	}
	return agentName(spec.Harness, def, known)
}

// agentName is the agent to show for a saved task's own harness and the default, when that is known.
func agentName(own, def string, known bool) (string, bool) {
	switch {
	case own != "":
		return own, false
	case known:
		return def, true
	}
	return "the default agent", false
}
