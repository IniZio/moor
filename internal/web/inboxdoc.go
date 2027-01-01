package web

import (
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// specNoun names a kind of spec proposal in the lines that say what an item or a push is about. A task's own spec reads
// as a saved task, as it always has there.
func specNoun(k domain.SpecKind) string {
	switch k {
	case domain.RepoSpecKind:
		return "repository settings"
	case domain.SettingsKind:
		return "organisation settings"
	case domain.BoxKind:
		return "Box's lines"
	case domain.SavedTaskKind, domain.TaskSpecKind:
	}
	return "saved task"
}

// settingsYAMLHref is where the organisation settings are read and edited as YAML.
const settingsYAMLHref = "/settings/yaml"

// tasklessDoc is the document a proposal with no task changes, as its card and its Done row name it: the title, where it
// opens, the button that opens it, and the label of the card's field that names it, none when the title says enough.
type tasklessDoc struct{ Title, Href, Open, Field string }

func tasklessDocOf(a domain.Ask) tasklessDoc {
	switch a.Spec.Kind() {
	case domain.SettingsKind:
		return tasklessDoc{"Organisation settings", settingsYAMLHref, "Open settings", ""}
	case domain.RepoSpecKind, domain.SavedTaskKind, domain.TaskSpecKind, domain.BoxKind:
	}
	return tasklessDoc{string(domain.SavedName(a.Spec.File)), savedTaskHref(a.Spec.File), "Open saved task", "Saved task"}
}

// staleHead starts the settle line and the Done row of an Apply that found the document moved on past the proposal's base.
const staleHead = "Gone stale: "

// staleLine is what an Apply says when the document moved on past the proposal's base, so nothing was applied. The Done
// row of the item links to the document, so the line does not say where to look.
func staleLine(a domain.Ask) string {
	return "The " + specNoun(a.Spec.Kind()) + " changed first, so nothing was applied."
}

// settleText is the line an answered item leaves in the list.
func settleText(a domain.Ask) string {
	switch {
	case a.Spec == nil:
		return "Answered: " + a.Answer
	case a.Applied():
		return "Applied: " + domain.FirstLine(a.Text)
	case a.Answer == domain.StaleAnswer:
		return staleHead + domain.FirstLine(a.Text)
	}
	return "Dropped: " + domain.FirstLine(a.Text)
}

func doneText(a domain.Ask) string {
	switch {
	case a.Spec == nil && a.Delivery == domain.AnswerUndelivered:
		return fmt.Sprintf("Answered %q, but it did not reach the agent: %s.", a.Answer, a.Undelivered)
	case a.Spec == nil:
		return fmt.Sprintf("Answered %q.", a.Answer)
	case a.Answer == domain.AllowPromptsAnswer && a.Decision != "":
		return a.Decision
	case a.Applied():
		return "Applied."
	case a.Answer == domain.StaleAnswer:
		return staleLine(a)
	}
	return "Dropped."
}
