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
// The held row is every key of a repository's settings, as RepoSpecKeys gives them, but the keys with a door of their
// own, so a key the settings gain is one a thread proposes, shown on its card.
var threadKeys = map[ThreadReach][]string{
	ReachLink: {string(NotifySlack)},
	ReachHeld: heldKeyNames(),
}

// ownDoors are the keys of a repository's settings that change only through a door of their own, by the reach that owns
// each: the slack key by the link, whose Apply checks the channel is the thread's own and the person's right to it, and
// writes the line itself. A held edit is never a second door to such a key.
var ownDoors = map[string]ThreadReach{
	string(NotifySlack): ReachLink,
}

// doorWords are how the propose tool's text says to go through the door of each reach.
var doorWords = map[ThreadReach]string{
	ReachLink: "a link to this thread's channel, which you propose by giving repository with why alone",
}

// OwnDoor is the reach that owns key, a key of a repository's settings that changes only through it, and false for a
// key with no door of its own.
func OwnDoor(key string) (ThreadReach, bool) {
	r, ok := ownDoors[key]
	return r, ok
}

func heldKeyNames() []string {
	return slices.DeleteFunc(repoSpecKeyNames(), func(k string) bool { _, own := ownDoors[k]; return own })
}

func repoSpecKeyNames() []string {
	var names []string
	for _, k := range RepoSpecKeys() {
		names = append(names, k.Name)
	}
	return names
}

// RefusedAt is the step of a thread's change of a repository's settings that a refusal stops: its propose keeps nothing,
// and its Apply saves nothing.
type RefusedAt string

const (
	// AtPropose is the propose of the change.
	AtPropose RefusedAt = "propose"
	// AtApply is the Apply of the change from its card.
	AtApply RefusedAt = "apply"
)

// nothingDone is the one place that says what a refusal at each step left undone.
var nothingDone = map[RefusedAt]string{
	AtPropose: "nothing was proposed",
	AtApply:   "nothing was saved",
}

// KeysRefusal is KeysRefusalAt for the propose of edits.
func (r ThreadReach) KeysRefusal(repo Repo, edits []SpecEdit) string {
	return r.KeysRefusalAt(AtPropose, repo, edits)
}

// KeysRefusalAt says why edits may not change the settings of repo by this reach, refused at step at, and is empty when
// every key is on the reach's row. It names each key off the row, so one such key refuses the whole change.
func (r ThreadReach) KeysRefusalAt(at RefusedAt, repo Repo, edits []SpecEdit) string {
	var off []string
	for _, e := range edits {
		if slices.Contains(threadKeys[r], e.Key) {
			continue
		}
		if door, own := ownDoors[e.Key]; own && door != r {
			return "The " + e.Key + " key of " + repo.String() + " changes only by " + doorWords[door] + ", so " + nothingDone[at] + "."
		}
		off = append(off, strconv.Quote(e.Key))
	}
	if len(off) == 0 {
		return ""
	}
	return "A thread changes only the " + keysNamed(threadKeys[r]) + " in the settings of " + repo.String() + ", and " + strings.Join(off, ", ") +
		" is not on that list, so " + nothingDone[at] + ". A person changes it on the repository's Settings page."
}

// keysNamed names keys as a sentence does: the setup key, or the hosts and read keys.
func keysNamed(keys []string) string {
	if len(keys) == 1 {
		return keys[0] + " key"
	}
	return strings.Join(keys[:len(keys)-1], ", ") + " and " + keys[len(keys)-1] + " keys"
}

// KeysChanged is the sentence of an applied change of a held repository's settings that names the keys it changed, in
// the settings' order, led by a space.
func KeysChanged(keys []string) string {
	if len(keys) == 0 {
		return " It changes no key."
	}
	return " It changes the " + keysNamed(keys) + "."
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

// HeldMore refuses edits that changed more of the settings of repo than the keys they name.
func HeldMore(repo Repo) string {
	return "These edits change more of the settings of " + repo.String() + " than the keys they name, so nothing was proposed. A person changes the rest on the repository's Settings page."
}

// HeldChangeLines are what the person reads of a change of the settings of repo beside its diff.
func HeldChangeLines(repo Repo) []string {
	return []string{"Changes these keys in the settings of " + repo.String() + ", which this thread holds through its link."}
}

// HeldRead is the answer to a read of the settings of repo at version n, whose text is text.
func HeldRead(repo Repo, n int, text string) string {
	head := "v" + strconv.Itoa(n) + " of the settings of " + repo.String()
	if strings.TrimSpace(text) == "" {
		return head + " is empty: it sets no key."
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return head + " follows.\n```yaml\n" + text + "```"
}

// KeyDiff is the change of one key of a repository's settings: the diff of its value before and after, each written the
// one way the settings encoder writes it.
type KeyDiff struct {
	Key  string
	Diff []DiffLine
}
