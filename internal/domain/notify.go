package domain

import (
	"slices"
	"strings"
)

// Watches is the scopes one person watches, from RepoScope and SpecScope, on top of what involves them.
type Watches map[string]bool

func RepoScope(r Repo) string     { return "repo:" + r.String() }
func SpecScope(n SpecName) string { return "spec:" + string(n) }

type Watch struct{ Scope, Name string }

// Through is the watch by which w reaches t: its saved task's when watched, else its repository's.
func (w Watches) Through(t Task) Watch {
	if t.Spec != nil && w[SpecScope(t.Spec.Name)] {
		return Watch{SpecScope(t.Spec.Name), string(t.Spec.Name)}
	}
	if w[RepoScope(t.Repo)] {
		return Watch{RepoScope(t.Repo), string(t.Repo.Path)}
	}
	return Watch{}
}

// Recipient is a person an ask is addressed to and the reason it reaches them.
type Recipient struct {
	Person Person
	Why    string
	Watch  Watch
}

// AskReach is an ask's to line. Nobody is true when no one's level covers a spec's ask and the people with push on
// its repository got it instead.
type AskReach struct {
	To     []Recipient
	Nobody bool
}

func (d AskReach) Names(p Person) bool {
	return slices.ContainsFunc(d.To, func(r Recipient) bool { return r.Person == p })
}

// Personal is true when p got the ask for what they did or were named in, not for watching.
func (d AskReach) Personal(p Person) bool {
	return slices.ContainsFunc(d.To, func(r Recipient) bool { return r.Person == p && r.Watch == (Watch{}) })
}

// Audience is who an ask can reach: everyone's watches, the people with push on the task's repository, and the people
// the ask's text names.
type Audience struct {
	Watches map[Person]Watches
	Push    func(Repo) []Person
	Named   func(Ask) []Person
	// Author is the person who wrote the pull request a task ran for, empty for a task with none or an author never
	// seen here. It may be nil.
	Author func(Task) Person
}

// author is who wrote the pull request of t, empty when unknown.
func (aud Audience) author(t Task) Person {
	if aud.Author == nil {
		return ""
	}
	return aud.Author(t)
}

// Involved lists who the end of t is for: its starter unless an event started it, and the author of its pull request.
func (aud Audience) Involved(t Task) []Person {
	var out []Person
	if t.StartedBy != "" && t.StartedBy.Kind() != PersonEvent {
		out = append(out, t.StartedBy)
	}
	if a := aud.author(t); a != "" && a != t.StartedBy {
		out = append(out, a)
	}
	return out
}

func repoName(r Repo) string {
	_, name, _ := strings.Cut(string(r.Path), "/")
	return name
}

// PromptReach is how a terminal prompt of t that only a person can answer reaches p, whose watches are w, and false
// when it does not: it reaches its starter when a person started it, and whoever watches its saved task or its
// repository when an event did.
func PromptReach(t Task, p Person, w Watches) (Recipient, bool) {
	switch through := w.Through(t); {
	case p == "":
	case t.StartedBy.Kind() != PersonEvent:
		return Recipient{Person: p, Why: "started it"}, p == t.StartedBy
	case through != Watch{}:
		return Recipient{Person: p, Why: "watching", Watch: through}, true
	}
	return Recipient{}, false
}

// AskTo says who ask a of task t reaches: its starter when StarterAnswers, the author of its pull request, those the
// ask names, and whoever watches its saved task or its repository.
func (aud Audience) AskTo(t Task, a Ask) AskReach {
	named := aud.Named(a)
	var d AskReach
	for _, p := range aud.candidates(t, a.Kind, named) {
		if r, ok := aud.reach(t, p, slices.Contains(named, p)); ok {
			d.To = append(d.To, r)
		}
	}
	if len(d.To) == 0 && (t.Spec != nil || t.Prepare != nil) {
		for _, p := range aud.Push(t.Repo) {
			d.To = append(d.To, Recipient{Person: p, Why: "push on " + repoName(t.Repo)})
		}
		d.Nobody = true
	}
	slices.SortFunc(d.To, func(x, y Recipient) int { return strings.Compare(string(x.Person), string(y.Person)) })
	return d
}

// BlockedTo says who the refused requests of t reach: its starter and its watchers, not its pull request's author.
func (aud Audience) BlockedTo(t Task) []Recipient {
	var out []Recipient
	for _, p := range aud.candidates(t, AskQuestion, nil) {
		if r, ok := aud.reach(t, p, false); ok && r.Why != "wrote its pull request" {
			out = append(out, r)
		}
	}
	return out
}

// StarterAnswers tells whether the person who started t is one an ask of kind k is for: not an event, and for a
// proposal, only a starter who decides.
func (t Task) StarterAnswers(k AskKind) bool {
	switch {
	case t.StartedBy == "" || t.StartedBy.Kind() == PersonEvent:
		return false
	case k.NeedsDecider():
		return t.StartedBy.Decides()
	}
	return true
}

// candidates are the people who watch something, the task's starter when ask kind k is for them, its pull request's
// author, and those named.
func (aud Audience) candidates(t Task, k AskKind, named []Person) []Person {
	people := slices.Clone(named)
	if t.StarterAnswers(k) {
		people = append(people, t.StartedBy)
	}
	if a := aud.author(t); a != "" {
		people = append(people, a)
	}
	for p := range aud.Watches {
		people = append(people, p)
	}
	slices.Sort(people)
	return slices.Compact(people)
}

// reach is how an ask of t reaches p, false when it does not. What p did or was named in comes before watching, so a
// person who started a task is not told they watch it.
func (aud Audience) reach(t Task, p Person, named bool) (Recipient, bool) {
	w := aud.Watches[p].Through(t)
	switch {
	case named:
		return Recipient{Person: p, Why: "named in it"}, true
	case p == t.StartedBy:
		return Recipient{Person: p, Why: "started it"}, true
	case p == aud.author(t):
		return Recipient{Person: p, Why: "wrote its pull request"}, true
	case t.Spec != nil && w.Scope == SpecScope(t.Spec.Name):
		return Recipient{Person: p, Why: "watching this saved task", Watch: w}, true
	case w.Scope != "":
		return Recipient{Person: p, Why: "watching " + repoName(t.Repo), Watch: w}, true
	}
	return Recipient{}, false
}

// FirstLine is text up to its first line break.
func FirstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

func FirstQuestion(text string) string {
	if q, _, ok := strings.Cut(text, "?"); ok {
		return q + "?"
	}
	return text
}

// Notice is something to tell people: an ask just made, or a task that just ended.
type Notice struct {
	Ask  *Ask
	Task TaskID
}

// Mentions lists the people among candidates whom text names with an @ and one of their labels, ignoring case.
func Mentions(text string, candidates []Person, labels func(Person) []string) []Person {
	low := strings.ToLower(text)
	var out []Person
	for _, p := range candidates {
		if slices.ContainsFunc(labels(p), func(l string) bool { return mentioned(low, "@"+strings.ToLower(l)) }) {
			out = append(out, p)
		}
	}
	return out
}

func mentioned(low, name string) bool {
	for from := 0; ; {
		i := strings.Index(low[from:], name)
		if i < 0 {
			return false
		}
		end := from + i + len(name)
		if end == len(low) || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789_-", rune(low[end])) {
			return true
		}
		from = end
	}
}

// CanBeTold tells whether anyone would hear of t's terminal prompt: the person who started it, or for a task an event
// started, someone who watches its saved task or its repository.
func CanBeTold(t Task, a Audience) bool {
	if t.StartedBy.Kind() != PersonEvent {
		return t.StartedBy != ""
	}
	for p, w := range a.Watches {
		if _, ok := PromptReach(t, p, w); ok {
			return true
		}
	}
	return false
}

// StuckFailure is the reason a task an event started fails with at a terminal prompt nobody answered: the line, then the
// screen.
func StuckFailure(screen string) string {
	lines := strings.Split(strings.TrimRight(screen, "\n"), "\n")
	return ReasonStuck + reasonBreak + strings.Join(lines[max(0, len(lines)-StuckScreenLines):], "\n")
}

// reasonBreak is the blank line that parts a reason's head, which goes wherever the reason is told, from its detail,
// which only the task's page shows.
const reasonBreak = "\n\n"

// ReasonHead parts a reason at its first blank line into its head and its detail, empty when it has none.
func ReasonHead(reason string) (head, detail string) {
	head, detail, _ = strings.Cut(strings.TrimSpace(reason), reasonBreak)
	return head, detail
}

// StuckScreenLines is how many of the screen's last lines the reason keeps.
const StuckScreenLines = 12

// ReasonStuck is the first line of the reason of a task that failed at a terminal prompt nobody answered.
const ReasonStuck = "nobody answered a terminal prompt"
