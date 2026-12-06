package domain

import (
	"slices"
	"strings"
	"time"
)

// Level is how much of a repository's or a task spec's asks reach a person: only those that involve them,
// every one, or none unless the ask names them.
type Level string

const (
	Participating Level = "participating"
	WatchAll      Level = "all"
	Ignore        Level = "ignore"
)

func ParseLevel(s string) (Level, bool) {
	l := Level(s)
	return l, l == Participating || l == WatchAll || l == Ignore
}

// Levels is one person's levels by scope, from RepoScope and SpecScope. A scope with none set is Participating.
type Levels map[string]Level

func RepoScope(r Repo) string     { return "repo:" + r.String() }
func SpecScope(n SpecName) string { return "spec:" + string(n) }

// For is the level that covers t: its spec's when set, which beats its repository's.
func (l Levels) For(t Task) Level {
	if t.Spec != nil {
		if v, ok := l[SpecScope(t.Spec.Name)]; ok {
			return v
		}
	}
	if v, ok := l[RepoScope(t.Repo)]; ok {
		return v
	}
	return Participating
}

// Recipient is a person an ask is addressed to and the reason it reaches them.
type Recipient struct {
	Person Person
	Why    string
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
	return slices.ContainsFunc(d.To, func(r Recipient) bool { return r.Person == p && !strings.HasPrefix(r.Why, "watching") })
}

// Audience is who an ask can reach: everyone's levels, the people with push on the task's repository, and the people
// the ask's text names.
type Audience struct {
	Levels map[Person]Levels
	Push   func(Repo) []Person
	Named  func(Ask) []Person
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

// AskTo says who ask a of task t reaches. A spec level of all, or a repository's when no spec level is set, watches
// every ask; otherwise the task's starter and anyone named are reached, and ignore drops all but those named.
func (aud Audience) AskTo(t Task, a Ask) AskReach {
	named := aud.Named(a)
	var d AskReach
	for _, p := range aud.candidates(t, named) {
		if why := aud.why(t, p, slices.Contains(named, p)); why != "" {
			d.To = append(d.To, Recipient{p, why})
		}
	}
	if len(d.To) == 0 && t.Spec != nil {
		for _, p := range aud.Push(t.Repo) {
			if aud.Levels[p].For(t) != Ignore {
				d.To = append(d.To, Recipient{p, "push on " + repoName(t.Repo)})
			}
		}
		d.Nobody = true
	}
	slices.SortFunc(d.To, func(x, y Recipient) int { return strings.Compare(string(x.Person), string(y.Person)) })
	return d
}

// candidates are the people whose level is set, the task's starter unless an event started it, its pull request's
// author, and those named.
func (aud Audience) candidates(t Task, named []Person) []Person {
	people := slices.Clone(named)
	if t.StartedBy != "" && t.StartedBy.Kind() != PersonEvent {
		people = append(people, t.StartedBy)
	}
	if a := aud.author(t); a != "" {
		people = append(people, a)
	}
	for p := range aud.Levels {
		people = append(people, p)
	}
	slices.Sort(people)
	return slices.Compact(people)
}

// why is the reason an ask of t reaches p, empty when it does not.
func (aud Audience) why(t Task, p Person, named bool) string {
	lvl := aud.Levels[p].For(t)
	switch {
	case lvl == WatchAll && t.Spec != nil && aud.Levels[p][SpecScope(t.Spec.Name)] == WatchAll:
		return "watching this saved task"
	case lvl == WatchAll:
		return "watching " + repoName(t.Repo)
	case named:
		return "named in it"
	case lvl == Participating && p == t.StartedBy:
		return "started it"
	case lvl == Participating && p == aud.author(t):
		return "wrote its pull request"
	}
	return ""
}

// ForYouItem is what one task puts in a person's For you filter: the newest thing that asks them or ended their task.
type ForYouItem struct {
	Task Task
	At   time.Time
	// Why is the line shown beside the task, and Personal is false for a task watched, which the count leaves out.
	Why      string
	Personal bool
}

// ForYouInput is what For you reads: the tasks and their asks that are still open (a proposal counts until the task is
// opened after it), and when me last opened each.
type ForYouInput struct {
	Me    Person
	Tasks []Task
	Asks  []Ask
	Seen  map[TaskID]time.Time
	Aud   Audience
	// Now ends a repository spec proposal that expired.
	Now time.Time
}

// ForYou lists the tasks that hold something for Me, newest first. An open ask or proposal to Me beats the end of Me's
// task, which shows until Me opens the task.
func ForYou(in ForYouInput) []ForYouItem {
	byTask := map[TaskID][]Ask{}
	for _, a := range in.Asks {
		byTask[a.Task] = append(byTask[a.Task], a)
	}
	var out []ForYouItem
	for _, t := range in.Tasks {
		if it, ok := in.itemOf(t, byTask[t.ID]); ok {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(x, y ForYouItem) int { return y.At.Compare(x.At) })
	return out
}

func (in ForYouInput) itemOf(t Task, asks []Ask) (ForYouItem, bool) {
	var best ForYouItem
	found := false
	for _, a := range asks {
		d := in.Aud.AskTo(t, a)
		if !in.counts(t, a) || !d.Names(in.Me) || (found && !a.Created.After(best.At)) {
			continue
		}
		best, found = ForYouItem{Task: t, At: a.Created, Why: askWhy(a, d.Personal(in.Me)), Personal: d.Personal(in.Me)}, true
	}
	if !found && slices.Contains(in.Aud.Involved(t), in.Me) && t.Ended() && t.EndedAt.After(in.Seen[t.ID]) {
		return ForYouItem{Task: t, At: t.EndedAt, Why: "ended, not opened since", Personal: true}, true
	}
	return best, found
}

// counts tells whether For you lists ask a of t: a spec proposal until it is decided or expires, another ask while it
// is open, and a change of the home proposed since t was last opened.
func (in ForYouInput) counts(t Task, a Ask) bool {
	if a.Spec != nil {
		return !a.Answered && !a.Expired(in.Now)
	}
	return a.Open() || (a.Kind == AskPropose && a.Created.After(in.Seen[t.ID]))
}

func askWhy(a Ask, personal bool) string {
	switch {
	case a.Spec != nil && a.Spec.File != "":
		return "saved task change for you: " + FirstLine(a.Text)
	case a.Spec != nil:
		return "repository settings change for you: " + FirstLine(a.Text)
	case a.Kind == AskPropose:
		return "home change for you: " + a.Branch
	case personal:
		return "asks you: " + FirstQuestion(a.Text)
	}
	return "asks: " + FirstQuestion(a.Text)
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
