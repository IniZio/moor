package domain

import (
	"strings"
)

// Area is one permission of a forge token. A token always asks the required areas its scope holds, and asks an
// optional one only where the installation it is minted from holds it, as Optional says.
type Area string

const (
	AreaContents     Area = "contents"
	AreaPullRequests Area = "pull_requests"
	AreaChecks       Area = "checks"
	AreaStatuses     Area = "statuses"
	AreaAlerts       Area = "alerts"
)

// areaDoc is what the model knows of an area: how a scope's text names it, how a person reads it in GitHub's own
// words, what it lets a task read, and whether a token may go without it.
type areaDoc struct {
	area     Area
	name     string
	title    string
	reads    string
	optional bool
}

// areaDocs lists the areas in the order a scope tells them. The adapter's token and the row a person reads both follow it.
var areaDocs = []areaDoc{
	{AreaContents, "contents", "Contents", "", false},
	{AreaPullRequests, "pull requests", "Pull requests", "", false},
	{AreaChecks, "checks", "Checks", "CI results", true},
	{AreaStatuses, "commit statuses", "Commit statuses", "CI results", true},
	{AreaAlerts, "Dependabot alerts", "Dependabot alerts", "Dependabot alerts", true},
}

func docOf(a Area) areaDoc {
	for _, d := range areaDocs {
		if d.area == a {
			return d
		}
	}
	return areaDoc{area: a, name: string(a), title: string(a)}
}

// Optional is true for an area a token goes without when the installation does not hold it: what a task reads of CI
// and of Dependabot. Contents and pull requests are required, and a token the installation cannot give them is refused.
func (a Area) Optional() bool { return docOf(a).optional }

// AreaAsk is one area a scope asks, at the level it asks it.
type AreaAsk struct {
	Area   Area
	Access AreaAccess
}

// Title is how GitHub's settings name the permission the ask is for: "Checks: read".
func (a AreaAsk) Title() string { return docOf(a.Area).title + ": " + string(a.Access) }

// Covers is true when a permission held at level a is enough for an ask of want, at that level or a higher one.
func (a AreaAccess) Covers(want AreaAccess) bool { return a >= want }

// area is where the scope keeps the level it asks of a.
func (s *ForgeScope) area(a Area) *AreaAccess {
	switch a {
	case AreaContents:
		return &s.Contents
	case AreaPullRequests:
		return &s.PullRequests
	case AreaChecks:
		return &s.Checks
	case AreaStatuses:
		return &s.Statuses
	case AreaAlerts:
		return &s.Alerts
	}
	return nil
}

// Asks lists the areas the scope asks, in the order areaDocs gives.
func (s ForgeScope) Asks() []AreaAsk {
	var out []AreaAsk
	for _, d := range areaDocs {
		if level := *s.area(d.area); level != "" {
			out = append(out, AreaAsk{d.area, level})
		}
	}
	return out
}

// AsksText names the asks as a person reads them: "contents: write and pull requests: read".
func AsksText(asks []AreaAsk) string {
	parts := make([]string, len(asks))
	for i, k := range asks {
		parts[i] = docOf(k.Area).name + ": " + string(k.Access)
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, " and ")
}

// Union is the scope that asks each area at the higher level of the two.
func (s ForgeScope) Union(o ForgeScope) ForgeScope {
	for _, d := range areaDocs {
		*s.area(d.area) = max(*s.area(d.area), *o.area(d.area))
	}
	return s
}

// Lack is what a minted token went without: the optional areas its scope asked that the installation on Repo does not
// hold at that level. The zero Lack is a token that went without nothing.
type Lack struct {
	Repo  Repo
	Areas []AreaAsk
}

// None is true for a token that went without nothing.
func (l Lack) None() bool { return len(l.Areas) == 0 }

// Detail is what a person reads of the lack, one sentence for each thing the missing areas would have let the task
// read: "CI results are not readable: the moor GitHub App on example-org lacks Checks: read and Commit statuses: read.
// An organisation owner can approve them in the App's settings."
func (l Lack) Detail() string {
	owner, _, _ := strings.Cut(string(l.Repo.Path), "/")
	var out []string
	seen := map[string]bool{}
	for _, d := range areaDocs {
		if d.reads == "" || seen[d.reads] {
			continue
		}
		seen[d.reads] = true
		if s := l.sentence(d.reads, owner); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// sentence tells which of the areas that let a task read what the installation on owner lacks, empty when it lacks none.
func (l Lack) sentence(what, owner string) string {
	var titles []string
	whole := true
	for _, d := range areaDocs {
		if d.reads != what {
			continue
		}
		if i := l.at(d.area); i >= 0 {
			titles = append(titles, l.Areas[i].Title())
		} else {
			whole = false
		}
	}
	if len(titles) == 0 {
		return ""
	}
	how := "are not readable"
	if !whole {
		how = "are only partly readable"
	}
	return what + " " + how + ": the moor GitHub App on " + owner + " lacks " + strings.Join(titles, " and ") + ". An organisation owner can approve them in the App's settings."
}

func (l Lack) at(a Area) int {
	for i, k := range l.Areas {
		if k.Area == a {
			return i
		}
	}
	return -1
}

// PhaseGitHubAccess is the phase of the note a task keeps once, to say its GitHub token went without an optional area.
// Its detail is Lack.Detail.
const PhaseGitHubAccess = "GitHub access"
