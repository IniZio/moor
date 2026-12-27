package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// AccessSource says who decided the GitHub access a task started with.
type AccessSource string

const (
	// AccessSettings is the repository's prompt settings, at a version.
	AccessSettings AccessSource = "settings"
	// AccessDefault is the read a prompt gets where the repository's prompt settings give none.
	AccessDefault AccessSource = "default"
	// AccessPicked is the person's own pick on the start form or in the tool.
	AccessPicked AccessSource = "picked"
	// AccessSavedTask is the saved task the run came from.
	AccessSavedTask AccessSource = "saved task"
	// AccessUnknown is a start that records none of these, such as a retry or a Prepare.
	AccessUnknown AccessSource = ""
)

// StartAccess is the GitHub access a task began with on its own repository, and who decided it. Version is the
// repository's settings version, for AccessSettings alone.
type StartAccess struct {
	Repo    Repo
	Actions []ForgeAction
	Source  AccessSource
	Version int
	// Changed says an applied ask set Actions after the task started, so Source is how it started and not why it holds
	// Actions now.
	Changed bool
	// Lacks is what the task's GitHub token went without, as Lack.Detail says it, empty when it went without nothing.
	Lacks string
}

// accessOrder is the order access is told in.
var accessOrder = []ForgeAction{ForgeRead, ForgePush, ForgePullRequest, ForgeAlerts}

func inOrder(actions []ForgeAction) []ForgeAction {
	var out []ForgeAction
	for _, a := range accessOrder {
		if slices.Contains(actions, a) {
			out = append(out, a)
		}
	}
	return out
}

// SettingsAccess is what the repository's prompt settings, at version, give a prompt started on repo. No grants is none
// set, which reads.
func SettingsAccess(repo Repo, grants []ForgeGrant, version int) StartAccess {
	if len(grants) == 0 {
		return StartAccess{Repo: repo, Actions: []ForgeAction{ForgeRead}, Source: AccessDefault}
	}
	var actions []ForgeAction
	for _, g := range grants {
		if g.Here {
			actions = append(actions, g.Reach()...)
		}
	}
	return StartAccess{Repo: repo, Actions: inOrder(actions), Source: AccessSettings, Version: version}
}

const (
	noteFromPrefix = "starting access from %s settings v"
	noteNoneSet    = "starting access read, none set in %s settings"
	noteRetry      = "retry of "
)

// StartNote is the note a start that took the repository's settings records, which StartAccessOf reads back.
func StartNote(a StartAccess) string {
	if a.Source == AccessDefault {
		return fmt.Sprintf(noteNoneSet, a.Repo.Path)
	}
	return fmt.Sprintf(noteFromPrefix, a.Repo.Path) + strconv.Itoa(a.Version)
}

const specAppliedTail = ": its permissions reach this run"

// SpecAppliedNote is the note a task leaves when an applied ask moves it to version of its spec file, whose permissions
// then reach the run. StartAccessOf reads it back.
func SpecAppliedNote(file string, version int, by Person) string {
	return fmt.Sprintf("%s v%d applied by %s%s", file, version, by, specAppliedTail)
}

// StartAccessOf is the GitHub access task t began with on its repository and who decided it, from what is stored: the
// grants it started with, the note a start from the repository's settings leaves, and how it was started.
func StartAccessOf(t Task, rows []EventRow) StartAccess {
	notes := noteTexts(rows)
	a := StartAccess{Repo: t.Repo, Actions: inOrder(t.Grant(t.Repo)), Changed: slices.ContainsFunc(notes, specApplied), Lacks: lacksNote(notes)}
	if source, version, ok := settingsNote(notes, t.Repo); ok {
		a.Source, a.Version = source, version
		return a
	}
	a.Source = unrecorded(t, notes)
	return a
}

// lacksNote is the detail of the note that says a token went without an optional area, empty when none says so.
func lacksNote(notes []string) string {
	for _, text := range notes {
		if phase, detail := NotePhase(text); phase == PhaseGitHubAccess {
			return detail
		}
	}
	return ""
}

// specApplied tells a note SpecAppliedNote wrote.
func specApplied(text string) bool {
	return strings.HasSuffix(text, specAppliedTail) && strings.Contains(text, " applied by ")
}

// settingsNote reads the note of a start that took repo's settings: where its access came from, and the version.
func settingsNote(notes []string, repo Repo) (AccessSource, int, bool) {
	for _, text := range notes {
		if text == fmt.Sprintf(noteNoneSet, repo.Path) {
			return AccessDefault, 0, true
		}
		if rest, ok := strings.CutPrefix(text, fmt.Sprintf(noteFromPrefix, repo.Path)); ok {
			if v, err := strconv.Atoi(rest); err == nil {
				return AccessSettings, v, true
			}
		}
	}
	return AccessUnknown, 0, false
}

// unrecorded is who decided the access of a start that left no note about the repository's settings: the person who
// picked it, or the saved task. A start by an event, a retry and a Prepare record no pick.
func unrecorded(t Task, notes []string) AccessSource {
	switch {
	case t.Spec != nil:
		return AccessSavedTask
	case t.Prepare != nil || t.StartedBy.Kind() == PersonEvent:
		return AccessUnknown
	case slices.ContainsFunc(notes, func(s string) bool { return strings.HasPrefix(s, noteRetry) }):
		return AccessUnknown
	}
	return AccessPicked
}

func noteTexts(rows []EventRow) []string {
	var out []string
	for _, r := range rows {
		var n NoteData
		if r.Kind == KindNote && json.Unmarshal(r.Data, &n) == nil {
			out = append(out, n.Text)
		}
	}
	return out
}
