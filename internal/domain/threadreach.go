package domain

import (
	"slices"
	"strconv"
	"strings"
)

// ThreadReach is how a thread that owns no repository changes the settings of one: by a link moor writes, or by edits
// of a repository the thread holds through an applied link. A change that names a repository carries it; the zero value
// is the link, as every ask stored before this field was.
type ThreadReach string

const (
	// ReachLink is the link of a repository to the thread's channel: moor writes its slack line.
	ReachLink ThreadReach = "link"
	// ReachHeld is the agent's keyed edits of the settings of a repository its thread holds through an applied link.
	ReachHeld ThreadReach = "held"
)

// threadKeys is the one rule of what a thread changes in the settings of a repository it owns none of: a row for each
// reach, and the keys of the settings that row may write. A key is a whole dotted path, matched as written.
var threadKeys = map[ThreadReach][]string{
	ReachLink: {string(NotifySlack)},
	ReachHeld: {"setup"},
}

// KeysRefusal says why edits may not change the settings of repo by this reach, and is empty when every key is on the
// reach's row. It names each key off the row, so one such key refuses the whole proposal.
func (r ThreadReach) KeysRefusal(repo Repo, edits []SpecEdit) string {
	var off []string
	for _, e := range edits {
		if !slices.Contains(threadKeys[r], e.Key) {
			off = append(off, strconv.Quote(e.Key))
		}
	}
	if len(off) == 0 {
		return ""
	}
	return "A thread changes only the " + strings.Join(threadKeys[r], ", ") + " key in the settings of " + repo.String() + ", and " + strings.Join(off, ", ") +
		" is not on that list, so nothing was proposed. A person changes it on the repository's Settings page."
}

// Holds tells whether t, a task that owns no repository, reaches repo on its forge with some access: the repository a
// link gave it, never the home it stands in and never one it merely names.
func (t Task) Holds(repo Repo) bool {
	return t.OwnsNoRepo && !sameRepo(t.Repo, repo) && slices.ContainsFunc(t.Repos, func(r TaskRepo) bool { return sameRepo(r.Repo, repo) && len(r.Actions) > 0 })
}

// SetupNotHeld refuses a read or an edit of the setup of name, which this thread holds no access to through a link to
// this channel. It says the same of a repository moor does not know, one with no settings, one it holds by its start and
// one whose link is gone, so it tells nothing of them.
func SetupNotHeld(name string) string {
	return "This thread holds no access to " + strconv.Quote(name) + " through a link to this channel, so it proposes no change to its settings. Link a repository to this channel first, with repository and why alone."
}

// SetupUnlinked refuses the Apply of a change of the setup of repo, whose settings no longer name this thread's channel
// in their slack line.
func SetupUnlinked(repo Repo) string {
	return "The slack line that linked " + repo.String() + " to this channel is gone from its settings, so this thread no longer changes its setup and nothing was saved. Ask the agent to propose the link again."
}

// SetupStale refuses the Apply of a change of the setup of repo, whose settings moved on to version n first.
func SetupStale(repo Repo, n int) string {
	return "The settings of " + repo.String() + " moved on to v" + strconv.Itoa(n) + " since the agent proposed this change, so nothing changed. Drop this and ask the agent to propose it again."
}

// SetupMore refuses an edit that changed more of the settings of repo than their setup line.
func SetupMore(repo Repo) string {
	return "These edits change more of the settings of " + repo.String() + " than their setup line, so nothing was proposed. A person changes the rest on the repository's Settings page."
}

// SetupLines are what the person reads of a change of the setup of repo beside its diff.
func SetupLines(repo Repo) []string {
	return []string{"Changes the setup line in the settings of " + repo.String() + ", which this thread holds through its link."}
}

// SetupRead is the answer to a read of the setup of repo at version n: its setup line and nothing else of its settings.
func SetupRead(repo Repo, n int, setup string) string {
	head := "v" + strconv.Itoa(n) + " of the setup of " + repo.String()
	if strings.TrimSpace(setup) == "" {
		return head + " is empty: it has no setup line."
	}
	return head + " is the setup line " + strconv.Quote(setup) + "."
}
