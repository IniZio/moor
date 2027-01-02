package web

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// pickInclude names the fields a pick sends back: the picked repository and the saved task the list serves.
const pickInclude = "#rpick [type=hidden]"

// pickShow is how many repositories the menu lists at once; a longer match says how many it holds.
const pickShow = 60

// pickSearchFrom is the fewest repositories whose menu gets a search field; a shorter list is read at a glance.
const pickSearchFrom = 8

// repoMenu is the repositories a task box offers and those the filter offers, with the lines about the lists when they
// are stale or missing. Picked is the repository the box has chosen, or zero while none is.
type repoMenu struct {
	Repos []domain.Repo
	Seen  []domain.Repo
	Note  string
	// Lead and Tail are Note cut around a link to Settings, for a forge that was never set up; both are empty otherwise.
	Lead, Tail string
	// Tries says to offer example jobs, which a person with no task yet gets.
	Tries  bool
	Picked domain.Repo
	// Hero draws the box large with a round send button, as Home does. It rides in a hidden field of the box, so the
	// pick and the start answer in the variant the page has.
	Hero bool
	// Save says the box offers to save its prompt as a saved task, which needs the saved task store and its form.
	Save bool
	// Agent is the agent a run takes when the box names none, for the Agent choice of the More options panel.
	Agent string
	// Lacks maps each agent to the agent key it needs that the signed-in person has stored no value of.
	Lacks map[string]string
	// Spec is the saved task whose Run the picker serves; it narrows the list to the repositories that Run offers.
	Spec string
	// Open draws a saved task's Run menu already open, as the Run on the Saved tasks list asks.
	Open bool
	// Boxes are the reader's own running or asleep held Boxes Home offers to start in, and Box the one picked, the
	// zero Box for a new Box of the task's own.
	Boxes []domain.Box
	Box   domain.Box
	// Hosts are the hosts a start or a new Box may ask for, none when there is no choice.
	Hosts     []formChoice
	installed []domain.Repo
	sight     domain.Sight
}

// locked is the line in place of Start for a person who sees want (or any repository) but may start on none.
func (m repoMenu) locked(want []domain.Repo) string {
	line := ""
	for _, r := range m.Seen {
		switch why := m.sight.Refusal(r); {
		case len(want) > 0 && !slices.Contains(want, r):
		case why == "":
			return ""
		case line == "":
			line = why
		}
	}
	return line
}

func (s *server) repoMenu(ctx context.Context) repoMenu {
	m := s.repoMenuOf(ctx)
	if m.Picked = s.lastRepo(ctx, m); m.Picked == (domain.Repo{}) && len(m.Repos) > 0 {
		m.Picked = m.Repos[0]
	}
	return m
}

// repoMenuOf is the menu with no repository picked, which costs no task query.
func (s *server) repoMenuOf(ctx context.Context) repoMenu {
	save := s.deps.TaskSpecs != nil && s.deps.SpecForms != nil
	if s.deps.Repos == nil {
		return repoMenu{Save: save}
	}
	list, sight := s.deps.Repos.List(ctx), sightOf(ctx)
	m := repoMenu{Save: save, Note: strings.TrimSpace(list.Note(s.now()) + " " + sight.Note()), sight: sight, installed: list.Repos}
	if lead, tail, ok := list.NotConnectedParts(); ok {
		m.Lead, m.Tail = lead, strings.TrimRight(tail+" "+sight.Note(), " ")
	}
	for _, repo := range oneEach(list.Repos) {
		if sight.Sees(repo) {
			m.Seen = append(m.Seen, repo)
		}
		if sight.Refusal(repo) == "" {
			m.Repos = append(m.Repos, repo)
		}
	}
	return m
}

// oneEach is rs with each repository once, where it first shows.
func oneEach(rs []domain.Repo) []domain.Repo {
	var out []domain.Repo
	for _, r := range rs {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// lastRepo is the repository of the person's newest task, so the box opens where they last worked.
func (s *server) lastRepo(ctx context.Context, m repoMenu) domain.Repo {
	person := personOf(ctx)
	if person == "" || s.deps.Tasks == nil || len(m.Seen) == 0 {
		return domain.Repo{}
	}
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{StartedBy: person, Limit: 1, Sight: m.sight})
	if err != nil || len(list.Items) == 0 || !slices.Contains(m.Seen, list.Items[0].Task.Repo) {
		return domain.Repo{}
	}
	return list.Items[0].Task.Repo
}

// forRun is the menu of a saved task's Run: the repositories that Run offers, the last used one picked when it is among them.
func (m repoMenu) forRun(e specEntry) repoMenu {
	m.Spec, m.Seen = e.Name, runRepos(e.Spec, m.Repos)
	if !slices.Contains(m.Seen, m.Picked) {
		m.Picked = domain.Repo{}
		if len(m.Seen) > 0 {
			m.Picked = m.Seen[0]
		}
	}
	return m
}

// with returns m with repo picked, when the person sees it.
func (m repoMenu) with(repo domain.Repo) repoMenu {
	if slices.Contains(m.Seen, repo) {
		m.Picked = repo
	}
	return m
}

func (m repoMenu) readOnly(r domain.Repo) bool { return m.sight.Refusal(r) != "" }

// why is the sentence that takes Start's place for the picked repository, or empty when a task can start there.
func (m repoMenu) why() string {
	if m.Picked == (domain.Repo{}) {
		return ""
	}
	if why := m.sight.Refusal(m.Picked); why != "" {
		return why + " Ask an owner for write access."
	}
	return m.sight.StartRefusal(m.Picked)
}

// matches lists the repositories whose name holds q, the picked one first, cut to pickShow, with how many matched.
func (m repoMenu) matches(q string) (rows []domain.Repo, total int) {
	q = strings.ToLower(strings.TrimSpace(q))
	var hit []domain.Repo
	for _, r := range m.Seen {
		if strings.Contains(string(r.Path), q) {
			hit = append(hit, r)
		}
	}
	if i := slices.Index(hit, m.Picked); i > 0 {
		hit = slices.Concat(hit[i:i+1], hit[:i], hit[i+1:])
	}
	return hit[:min(len(hit), pickShow)], len(hit)
}

// missing is what a search that matched nothing says. A typed repository the app is not installed on carries the link
// to install it, and one installed but out of the person's reach says so.
type missing struct {
	Line string
	Link string
	Name string
}

func (m repoMenu) missing(q string) missing {
	repo, err := domain.ParseRepo(strings.TrimSpace(q))
	switch {
	case err != nil:
		return missing{Line: "No repository matches."}
	case slices.Contains(m.installed, repo):
		return missing{Line: m.sight.Refusal(repo)}
	}
	owner, _, _ := strings.Cut(string(repo.Path), "/")
	return missing{
		Line: "The app is not installed on " + string(repo.Path) + ". An organisation owner can add it.",
		Link: "https://" + string(repo.Host) + "/organizations/" + owner + "/settings/installations",
		Name: forgeName(repo.Host),
	}
}

func forgeName(h domain.RepoHost) string {
	if h == domain.DefaultRepoHost {
		return "GitHub"
	}
	return string(h)
}

// heroMenu is m drawn as Home draws it: the large box, with the agent a run takes when none is picked.
func (s *server) heroMenu(ctx context.Context, m repoMenu) repoMenu {
	m.Hero, m.Boxes = true, s.ownBoxes(ctx)
	return s.withAgent(ctx, m)
}

// ownBoxes are the held Boxes the reader made that a task may start in now or on waking.
func (s *server) ownBoxes(ctx context.Context) []domain.Box {
	all, err := s.heldBoxes(ctx)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(all, func(b domain.Box) bool {
		return b.Owner != personOf(ctx) || (b.State != domain.HeldBoxRunning && b.State != domain.HeldBoxAsleep)
	})
}

// inBox is m with the Box named picked, and the repository that Box was made for, which a task in it works on.
func (m repoMenu) inBox(name string) repoMenu {
	for _, b := range m.Boxes {
		if string(b.Name) == name {
			m.Box = b
		}
	}
	if m.boxRepo() {
		m = m.with(m.Box.Repo)
	}
	return m
}

// boxRepo says the picked Box was made for a repository, which then stands in place of the reader's pick.
func (m repoMenu) boxRepo() bool { return m.Box.Repo.Path != "" }

// boxChoice is how the Box choice names b.
func boxChoice(b domain.Box) string {
	if b.State == domain.HeldBoxAsleep {
		return "Box " + string(b.Name) + ", asleep"
	}
	return "Box " + string(b.Name)
}

// withAgent is m with the agent a run takes when none is picked, which the panel's Agent select names first.
func (s *server) withAgent(ctx context.Context, m repoMenu) repoMenu {
	m.Agent, m.Lacks, m.Hosts = domain.DefaultHarness, s.keysLacked(ctx), s.hostChoices(ctx)
	if s.deps.Settings != nil {
		if doc, err := s.deps.Settings.Newest(ctx); err == nil && doc.Harness != "" {
			m.Agent = doc.Harness
		}
	}
	return m
}

func (m repoMenu) label() string {
	if m.Picked == (domain.Repo{}) {
		return "Pick a repository"
	}
	return string(m.Picked.Path)
}

func (m repoMenu) holds() string { return grouped(len(m.Seen)) }

func (m repoMenu) searchable() bool { return len(m.Seen) >= pickSearchFrom }

// grouped writes n with thousands separators, as the mock does.
func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// tryTexts are the example jobs a person with no task yet can put in the box.
var tryTexts = []string{
	"Explain how sign-in works in this repository",
	"Find the flaky tests and say why each one flakes",
	"Upgrade one outdated dependency and open a pull request",
}

// pickWrapClass sets the picker in a saved task's Run menu across the menu's width.
func pickWrapClass(m repoMenu) string {
	if m.Spec != "" {
		return "os-search-select mo-pick mo-pick-inline"
	}
	return "os-search-select mo-pick"
}

func pickVals(r domain.Repo) string { return `{"repository":"` + r.String() + `"}` }

// heroAttrs is the variant of the composer: Home draws the package's hero box, and the Tasks page its inline row.
func heroAttrs(hero bool) templ.Attributes {
	if hero {
		return templ.Attributes{"data-variant": "hero", "data-note": ""}
	}
	return templ.Attributes{"data-variant": "inline"}
}

// lackAttrs says on an agent's option the words and the link for the key the person lacks to run it, for the page to show
// when that agent is picked.
func (m repoMenu) lackAttrs(agent string) templ.Attributes {
	key := m.Lacks[agent]
	if key == "" {
		return nil
	}
	return templ.Attributes{"data-need": (&domain.MissingKeyError{Agent: agent, Key: key}).Need() + ".", "data-set": setKeyHref(key)}
}

// footClass makes Start the composer's end slot on the Tasks page. In the hero box the end slot also holds the repository
// button, so Start is a part of it.
func footClass(hero bool) string {
	if hero {
		return "mo-foot"
	}
	return "os-composer-end mo-foot"
}

func promptHint(hero bool) string {
	if hero {
		return "Describe a job on a repository. The agent works in a Box and shows you the result."
	}
	return "What should the agent do?"
}
