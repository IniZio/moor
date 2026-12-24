package web

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// diffedSettings reads a long document against version 33: one line changed near the top, one near the end, and
// "far line" in the middle, which is further than two lines from either change.
type diffedSettings struct{ SettingsService }

func (diffedSettings) DiffFrom(_ context.Context, base int, _ string) ([]domain.DiffLine, error) {
	if base != 33 {
		return nil, fmt.Errorf("settings v%d: %w", base, domain.ErrNotFound)
	}
	var lines []domain.DiffLine
	for i := range 40 {
		lines = append(lines, domain.DiffLine{Kind: domain.DiffSame, Text: fmt.Sprintf("kept line %d", i)})
	}
	lines[20].Text = "far line"
	lines[2] = domain.DiffLine{Kind: domain.DiffRemoved, Text: "old host"}
	lines[37] = domain.DiffLine{Kind: domain.DiffAdded, Text: "new host"}
	return lines, nil
}

func settingsItem(t *testing.T) (domain.InboxItem, domain.Ask) {
	t.Helper()
	ask := domain.Ask{
		ID: 7, Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Open the files host\nThe agent needs it", Created: start,
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 33, Text: "x"},
	}
	aud := domain.Audience{Named: func(domain.Ask) []domain.Person { return nil }, Savers: func(string) []domain.Person { return []domain.Person{"Ken"} }}
	waiting := domain.InboxOf(domain.InboxInput{Me: "Ken", Aud: aud, Asks: []domain.Ask{ask}, Now: start, Since: start.AddDate(0, 0, -1)}).Waiting
	if len(waiting) != 1 {
		t.Fatalf("waiting for the person who saved the settings = %+v", waiting)
	}
	return waiting[0], ask
}

func TestTheCardOfAProposalOfTheSettingsNamesThemLinksToThemAndCutsTheDiffAsEveryCardDoes(t *testing.T) {
	it, _ := settingsItem(t)
	s := &server{deps: Deps{Settings: diffedSettings{}}}
	c := s.cardOf(context.Background(), it, personNames{}, start)
	if c.Title != "Organisation settings" || c.Source != "Organisation settings" || c.SourceHref != "/settings/yaml" || c.Head != "Open the files host" {
		t.Errorf("the card is titled %q from %q at %q, headed %q", c.Title, c.Source, c.SourceHref, c.Head)
	}
	if c.Href != "/settings/yaml" || c.Open != "Open settings" || c.TaskID != "" || c.AskID != "7" || c.Act != actDecide {
		t.Errorf("the card opens %q as %q, task %q, ask %q, acts %v", c.Href, c.Open, c.TaskID, c.AskID, c.Act)
	}
	if c.Version != "Version 33 → 34" || c.Apply != "Apply to v34" || c.Why != "You saved the organisation settings" {
		t.Errorf("the card says %q, %q and %q", c.Version, c.Apply, c.Why)
	}
	if len(c.Diff) != 11 || c.Diff[5].Text != "…" || c.Diff[2].Text != "old host" || c.Diff[10].Text != "kept line 39" {
		t.Errorf("the diff has %d lines %+v, want the 4 changed ones with two lines around each and the gap mark: 11", len(c.Diff), c.Diff)
	}
	d := inboxDetail{inboxCard: c}
	html := renderText(t, inboxEvent(d)) + renderText(t, inboxAnswerBar(d))
	drawn(t, "the card", html, []string{"old host", "kept line 4", "kept line 35", "kept line 39", "…", "Apply to v34", `value="Apply"`, `value="Drop"`, "Open the files host"}, []string{"far line", "kept line 5", "kept line 34", "saved task"})
}

func TestTheDoneRowAndTheSummaryOfAProposalOfTheSettingsNameThemAndNotASavedTask(t *testing.T) {
	it, ask := settingsItem(t)
	if got := inboxSummary(it); got != "organisation settings change: Open the files host · You saved the organisation settings" {
		t.Errorf("summary %q", got)
	}
	ask.Answered, ask.Answer, ask.By, ask.AnsweredAt = true, domain.ApplyAnswer, "Ken", start
	done := domain.InboxItem{Kind: domain.InboxProposal, Task: it.Task, Ask: &ask, DoneAt: start}
	row := (&server{}).rowOfDone(done, "Ken", personNames{}, start)
	if row.Head != "You applied: Open the files host" || row.Sub != "Organisation settings" || row.Href != "/settings/yaml" {
		t.Errorf("the done row is %+v", row)
	}
	if got := staleLine(ask); got != "The organisation settings changed first, so nothing was applied." {
		t.Errorf("the stale line is %q", got)
	}
}

func TestAStaleApplyReadsTheSameForEveryKindOfProposalAndNamesItsDocument(t *testing.T) {
	for file, noun := range map[string]string{
		domain.SettingsDoc:        "organisation settings",
		"":                        "repository settings",
		"tasks/pr-evidence.yaml":  "saved task",
		domain.OwnSpecFile("812"): "saved task",
	} {
		ask := domain.Ask{
			ID: 8, Kind: domain.AskPropose, Text: "Open the files host\nThe agent needs it", Answered: true, Answer: domain.StaleAnswer, By: "Ken", AnsweredAt: start,
			Spec: &domain.SpecChange{File: file, Base: 3, Text: "x"},
		}
		line := "The " + noun + " changed first, so nothing was applied."
		if got := staleLine(ask); got != line {
			t.Errorf("%q: the stale line is %q, want %q", file, got, line)
		}
		if got := doneText(ask); got != line {
			t.Errorf("%q: the done text is %q, want %q", file, got, line)
		}
		if got := settleText(ask); got != "Gone stale: Open the files host" {
			t.Errorf("%q: the settle line is %q", file, got)
		}
		done := domain.InboxItem{Kind: domain.InboxProposal, Task: domain.Task{ID: "7"}, Ask: &ask, DoneAt: start}
		if row := (&server{}).rowOfDone(done, "Ken", personNames{}, start); row.Head != "Gone stale: Open the files host" {
			t.Errorf("%q: the done row reads %q", file, row.Head)
		}
	}
}

// proposalFields draws the detail of the card of the proposal that changes file, and gives its fields as "name: value".
func proposalFields(t *testing.T, file string) []string {
	t.Helper()
	ask := domain.Ask{ID: 8, Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Open the files host", Created: start, Spec: &domain.SpecChange{File: file, Base: 3, Text: "x"}}
	s := &server{}
	cards := []inboxCard{s.tasklessCardOf(context.Background(), domain.InboxItem{Kind: domain.InboxProposal, Ask: &ask, At: start}, personNames{}, start)}
	var out []string
	for _, f := range s.detailOf(context.Background(), cards, 0, personNames{}).Fields {
		out = append(out, f.Name+": "+f.Value)
	}
	return out
}

func TestTheCardOfAProposalOfTheSettingsNamesWhoProposedAndHasNoSavedTaskField(t *testing.T) {
	got := proposalFields(t, domain.SettingsDoc)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Proposed by: ") || strings.Contains(strings.Join(got, "|"), "Saved task") {
		t.Errorf("the fields of the card of the settings are %q, want only Proposed by", got)
	}
}

func TestTheCardOfAProposalOfASavedTaskWithNoTaskNamesTheSavedTaskThenWhoProposed(t *testing.T) {
	got := proposalFields(t, domain.SavedSpecDir+"dependency-check.yaml")
	if len(got) != 2 || got[0] != "Saved task: dependency-check" || !strings.HasPrefix(got[1], "Proposed by: ") {
		t.Errorf("the fields of the card of a saved task are %q, want Saved task: dependency-check, then Proposed by", got)
	}
}
