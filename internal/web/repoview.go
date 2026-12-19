package web

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(line); len(r) > maxReason {
		return string(r[:maxReason]) + "…"
	}
	return line
}

func readyWords(u *domain.WarmRow, now time.Time) string {
	return fmt.Sprintf("Ready, built %s from %s at %s", ago(now, u.BuiltAt), u.Branch, u.Commit.Short())
}

func failedWords(f *domain.WarmRow, now time.Time) string {
	return withReason("Failed "+ago(now, f.Ended()), f.Failure)
}

// withReason follows words with the first line of why a build failed, after a colon only when that line has words.
func withReason(words, failure string) string {
	if line := firstLine(failure); line != "" {
		return words + ": " + line
	}
	return words
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", max(n>>10, 1))
}

func buildTook(w *domain.WarmRow) string {
	if w.StartedAt.IsZero() || !w.EndedAt.After(w.StartedAt) {
		return ""
	}
	return lasted(w.StartedAt, w.EndedAt)
}

var preparingWords = map[domain.WarmPhase]string{
	domain.WarmPreparing: "Preparing: an agent runs the setup command",
	domain.WarmSaving:    "Setup worked, saving what it made",
	domain.WarmChecking:  "Saved, running setup again to check it",
}

// warmWords words a machine's state: what is under way, else the state tasks start from and any newer failure.
func warmWords(m domain.RepositoryMachine, now time.Time) (headline, detail string, group domain.StateGroup) {
	pick := m.Pick()
	if a := m.Active(); a != nil {
		headline, group = "Queued", domain.GroupQueued
		if a.Phase == domain.WarmBuilding {
			headline, group = "Building…", domain.GroupRunning
		}
		if words, ok := preparingWords[a.Phase]; ok {
			headline, group = words, domain.GroupRunning
		}
		if pick.Use != nil {
			detail = readyWords(pick.Use, now)
		}
		return headline, detail, group
	}
	switch {
	case pick.Use != nil && pick.Failed != nil:
		return readyWords(pick.Use, now), withReason("A newer build failed "+ago(now, pick.Failed.Ended()), pick.Failed.Failure), domain.GroupDone
	case pick.Use != nil:
		return readyWords(pick.Use, now), "", domain.GroupDone
	case pick.Failed != nil:
		return failedWords(pick.Failed, now), "", domain.GroupFailed
	}
	return "None yet", "", statePending
}

func captionOf(w *domain.WarmRow, now time.Time) string {
	s := "Last build " + string(w.Phase) + " " + ago(now, w.Ended()) + " from " + w.Branch + " at " + w.Commit.Short()
	if d := buildTook(w); d != "" {
		s += ", took " + d
	}
	if w.ImageBytes > 0 {
		s += ", image " + sizeText(w.ImageBytes)
	}
	return s
}

func machineViewOfRepo(m domain.RepositoryMachine, now time.Time) repoMachineView {
	v := repoMachineView{Name: m.Name, Offline: m.State != domain.MachineLinked && m.State != domain.MachineDraining}
	v.Headline, v.Detail, v.Group = warmWords(m, now)
	if m.Mirror != nil {
		v.Mirror = domain.GitCacheLine(m.Mirror.Line(now))
	}
	if a := m.Active(); a != nil && a.Phase == domain.WarmBuilding && !a.StartedAt.IsZero() {
		v.Dur = lasted(a.StartedAt, now)
	}
	if a := cmp.Or(m.Active(), m.Last()); a != nil {
		v.Task = string(a.Task)
	}
	v.Kind, v.Line = glyphOfGroup(v.Group), machineLine(m)
	v.Branch, v.Sha, v.Took, v.Image, v.Age = buildFacts(shownBuild(m), now)
	if last := m.Last(); last != nil {
		v.lastBuild(last, now)
	}
	return v
}

// buildFacts are the facts a machine's row shows of a build, each empty when there is no build.
func buildFacts(row *domain.WarmRow, now time.Time) (branch, sha, took, image, age string) {
	if row == nil {
		return "", "", "", "", ""
	}
	if row.ImageBytes > 0 {
		image = sizeText(row.ImageBytes)
	}
	return row.Branch, row.Commit.Short(), buildTook(row), image, shortAgo(now, cmp.Or(row.Ended(), row.QueuedAt))
}

// lastBuild fills in the newest build's caption and output, opened under its row when it failed.
func (v *repoMachineView) lastBuild(last *domain.WarmRow, now time.Time) {
	v.Caption, v.Open = captionOf(last, now), last.Phase == domain.WarmFailed
	v.Dur = cmp.Or(v.Dur, buildTook(last))
	if last.Output != "" {
		v.Log = strings.Split(last.Output, "\n")
	}
}

// shownBuild is the build a machine's row speaks of: the one under way, else the one tasks start from, else the
// newest failure.
func shownBuild(m domain.RepositoryMachine) *domain.WarmRow {
	pick := m.Pick()
	return cmp.Or(m.Active(), pick.Use, pick.Failed)
}

// glyphOfGroup is the state glyph of a machine's state group, empty for none yet.
func glyphOfGroup(g domain.StateGroup) string {
	switch g {
	case domain.GroupRunning:
		return "working"
	case domain.GroupQueued:
		return "queued"
	case domain.GroupDone:
		return "done"
	case domain.GroupFailed:
		return "failed"
	case domain.GroupCancelled:
	}
	return ""
}

// machineLine words a machine's state in a few words, the row's line; its build output says the rest.
func machineLine(m domain.RepositoryMachine) string {
	pick := m.Pick()
	switch a := m.Active(); {
	case a != nil && a.Phase == domain.WarmQueued:
		return "Queued"
	case a != nil && a.Phase == domain.WarmBuilding:
		return "Building"
	case a != nil:
		return preparingWords[a.Phase]
	case pick.Use != nil:
		return "Ready"
	case pick.Failed != nil:
		return withReason("Failed", pick.Failed.Failure)
	}
	return "None yet"
}

// boxOf sums a repository's machines up: one under way first, else how many are ready for tasks to start from, else
// a failure. A failure where another machine is ready does not stop tasks, so its row says so on the repository's page.
func boxOf(ms []repoMachineView) repoBoxView {
	ready, age := 0, ""
	for _, m := range ms {
		if m.Kind == "done" {
			ready++
			age = cmp.Or(age, m.Age)
		}
	}
	for _, kind := range []string{"working", "queued", "done", "failed"} {
		for _, m := range ms {
			switch {
			case m.Kind != kind:
			case kind == "done":
				return repoBoxView{Kind: kind, Line: "Ready on " + plural(ready, "machine"), Age: age}
			case kind == "failed":
				return repoBoxView{Kind: kind, Line: "Failed on " + m.Name + strings.TrimPrefix(m.Line, "Failed"), Age: m.Age}
			default:
				return repoBoxView{Kind: kind, Line: strings.TrimSuffix(m.Line, "…") + " on " + m.Name, Age: m.Age}
			}
		}
	}
	return repoBoxView{Line: "None yet"}
}

// boxPart lets a failed or preparing Box say its sentence on a line of its own; any other state is one short meta.
func boxPart(kind string) string {
	if kind == "failed" || kind == "working" {
		return "line"
	}
	return "meta"
}
