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
// words, and whether a token may go without it.
type areaDoc struct {
	area     Area
	name     string
	title    string
	optional bool
}

// areaDocs lists the areas in the order a scope tells them. The adapter's token and the row a person reads both follow it.
var areaDocs = []areaDoc{
	{AreaContents, "contents", "Contents", false},
	{AreaPullRequests, "pull requests", "Pull requests", false},
	{AreaChecks, "checks", "Checks", true},
	{AreaStatuses, "commit statuses", "Commit statuses", true},
	{AreaAlerts, "Dependabot alerts", "Dependabot alerts", true},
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
// hold at that level. The zero Lack is a token that went without nothing. The portal logs it once for each owner.
type Lack struct {
	Repo  Repo
	Areas []AreaAsk
}

// None is true for a token that went without nothing.
func (l Lack) None() bool { return len(l.Areas) == 0 }
