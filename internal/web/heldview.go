package web

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// HeldOuts reads the held-out runs of a task's merged home changes, and the run a Try belongs to.
type HeldOuts interface {
	HeldOutsOf(ctx context.Context, task domain.TaskID) ([]domain.HeldOutRun, error)
	HeldOutOfTry(ctx context.Context, id domain.TryID) (domain.HeldOutRun, bool, error)
}

// heldView is the merged home change's line on the Run page and the held-out run beside it.
type heldView struct {
	Change, Merged string
	// State is running, kept, lost or unjudged; Mark is its icon. Href is empty while the run is not judged.
	State string
	Mark  domain.StateGroup
	Text  string
	Href  string
}

// heldOutsOf draws the held-out runs of the changes the task proposed, newest first. A store that cannot read them
// leaves the lines out.
func (s *server) heldOutsOf(ctx context.Context, t domain.Task, asks []askView) []heldView {
	if s.deps.HeldOuts == nil || s.deps.HomeTries == nil {
		return nil
	}
	runs, err := s.deps.HeldOuts.HeldOutsOf(ctx, t.ID)
	if err != nil {
		return nil
	}
	out := make([]heldView, 0, len(runs))
	for _, run := range runs {
		v, err := s.heldOf(ctx, run, asks)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}

func (s *server) heldOf(ctx context.Context, run domain.HeldOutRun, asks []askView) (heldView, error) {
	v := heldView{Change: "Home change, pull request #" + strconv.Itoa(run.Pull), Merged: "Merged into main as " + run.To.Short() + " · " + when(run.At)}
	revert := ""
	for _, a := range asks {
		if strings.HasSuffix(a.Change, "/pull/"+strconv.Itoa(run.Pull)) {
			v.Change = "Home change on " + a.Branch
		}
		if a.State == askRevert && run.Change != "" && a.Branch == run.Change {
			revert = "#ask-" + a.ID
		}
	}
	tries, err := s.heldTries(ctx, run)
	if err != nil {
		return v, err
	}
	var rows []domain.TryRow
	for _, t := range tries {
		rows = append(rows, t.rows...)
	}
	v.Mark, v.Text = heldLine(run, rows, revert)
	v.State, v.Href = heldLink(run.Verdict, tries, revert)
	return v, nil
}

// heldLink is the state's class and where its words lead: nowhere while the run is not judged, the revert ask on a
// loss that asked one, else the compare page of the first Try, or of the first one that lost.
func heldLink(verdict string, tries []heldTry, revert string) (state, href string) {
	if len(tries) > 0 {
		href = tries[0].href
	}
	switch verdict {
	case "":
		return "running", ""
	case domain.HeldOutLost:
		for _, t := range tries {
			if j := domain.JudgeHeldOut(t.rows); j.Cand < j.Base {
				href = t.href
				break
			}
		}
		if revert != "" {
			href = revert
		}
		return verdict, href
	case "kept":
		return verdict, href
	}
	return "unjudged", href
}

// heldTry is one Try of a run with its case rows, each case named with its spec so two specs' cases never share a
// name as the judge reads them.
type heldTry struct {
	href string
	rows []domain.TryRow
}

func (s *server) heldTries(ctx context.Context, run domain.HeldOutRun) ([]heldTry, error) {
	out := make([]heldTry, 0, len(run.Tries))
	for _, id := range run.Tries {
		try, err := s.deps.HomeTries.LoadTry(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("held-out try %d: %w", id, err)
		}
		rows, err := s.tryRows(ctx, try)
		if err != nil {
			return nil, fmt.Errorf("held-out try %d: %w", id, err)
		}
		for i := range rows {
			rows[i].Case = try.Spec + " on " + rows[i].Case
		}
		out = append(out, heldTry{href: "/tries/" + strconv.FormatInt(int64(id), 10), rows: rows})
	}
	return out, nil
}

// heldLine is the icon and the words of the run's part of the merged line, by its verdict.
func heldLine(run domain.HeldOutRun, rows []domain.TryRow, revert string) (domain.StateGroup, string) {
	cases, judged := caseCount(rows), domain.JudgeHeldOut(rows)
	of := ""
	if cases > 0 {
		of = " of " + plural(cases, "case")
	}
	switch run.Verdict {
	case "":
		if cases == 0 {
			return domain.GroupRunning, "Held-out running"
		}
		return domain.GroupRunning, "Held-out running, " + strconv.Itoa(endedCases(rows)) + of
	case domain.HeldOutLost:
		text := "Held-out lost " + strconv.Itoa(max(judged.Base-judged.Cand, 1)) + of
		if revert != "" {
			text += ", revert asked above"
		}
		return domain.GroupFailed, text
	case "kept":
		return domain.GroupDone, "Held-out kept, 0 losses in " + plural(cases, "case")
	}
	return domain.GroupCancelled, "Held-out unjudged, " + strconv.Itoa(cases-judged.Judged) + of + " had no pass or fail"
}

func caseCount(rows []domain.TryRow) int {
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Case] = true
	}
	return len(seen)
}

// endedCases counts the cases whose two arms both ended; rows come in the order the cases ran, an arm each.
func endedCases(rows []domain.TryRow) int {
	ended := map[string]int{}
	for _, r := range rows {
		if r.Minutes >= 0 {
			ended[r.Case]++
		}
	}
	n := 0
	for _, e := range ended {
		if e >= 2 {
			n++
		}
	}
	return n
}
