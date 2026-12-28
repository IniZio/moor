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
// The held row is every key of a repository's settings, as RepoSpecKeys gives them, so a key the settings gain is one a
// thread proposes, shown on its card.
var threadKeys = map[ThreadReach][]string{
	ReachLink: {string(NotifySlack)},
	ReachHeld: repoSpecKeyNames(),
}

func repoSpecKeyNames() []string {
	var names []string
	for _, k := range RepoSpecKeys() {
		names = append(names, k.Name)
	}
	return names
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
	return "A thread changes only the " + keysNamed(threadKeys[r]) + " in the settings of " + repo.String() + ", and " + strings.Join(off, ", ") +
		" is not on that list, so nothing was proposed. A person changes it on the repository's Settings page."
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

// KeyDiff is the part of a diff of a repository's settings that holds one key: every line of it, as the whole diff marks
// it. Key is empty for the lines before the first key.
type KeyDiff struct {
	Key  string
	Diff []DiffLine
}

// DiffByKey is diff, a whole diff of a repository's settings, as one part per key it changes, in the settings' key
// order, the lines before any key first. A line that starts a key at the left margin starts that key's part.
func DiffByKey(diff []DiffLine) []KeyDiff {
	parts := map[string][]DiffLine{}
	changed := map[string]bool{}
	key := ""
	for _, l := range diff {
		if k, ok := topKey(l.Text); ok {
			key = k
		}
		parts[key] = append(parts[key], l)
		changed[key] = changed[key] || l.Kind != DiffSame
	}
	var out []KeyDiff
	for _, k := range append([]string{""}, repoSpecKeyNames()...) {
		if changed[k] {
			out = append(out, KeyDiff{Key: k, Diff: parts[k]})
		}
	}
	return out
}

// topKey is the key of the settings a line starts at the left margin, as name: or "name":.
func topKey(line string) (string, bool) {
	name, _, ok := strings.Cut(line, ":")
	name = strings.Trim(name, "\"'")
	return name, ok && slices.Contains(repoSpecKeyNames(), name)
}
