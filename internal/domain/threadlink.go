package domain

import (
	"fmt"
	"strings"
)

// What the propose tool answers a call that names a repository to link, when it refuses it.
const (
	LinkAlone    = "Give repository with why alone to link it, with why and edits of the setup key to change its setup, or with nothing else to read its setup, and target repo_spec or no target: moor takes no text or files with it."
	LinkOwnRepo  = "Only a thread with no repository of its own links a repository to its channel; propose this repository's settings with target repo_spec instead."
	LinkNoThread = "This task has no Slack thread, so it has no channel to link a repository to."
	LinkPrompt   = "To link a repository moor knows to this channel, call propose with why and repository alone. A person applies the link in this thread."
)

// LinkUnknown refuses a link of name, which is no repository moor's GitHub App is installed on. The Repositories page cannot
// add one, so the next step is to install the App on it, at install, the page GitHub shows for that, empty while moor does
// not know it.
func LinkUnknown(name, install string) string {
	step := "A GitHub owner installs the App on it from the App's page on GitHub."
	if install != "" {
		step = "Give the person this page to install the App on it: " + install + "."
	}
	return name + " is not a repository moor's GitHub App is installed on, so moor cannot link it. " + step + " Propose the link again once it is installed."
}

// LinkElsewhere refuses a link of repo, whose settings link it to channel already.
func LinkElsewhere(repo Repo, channel string) string {
	return repo.String() + " is linked to Slack channel " + channel + " already. A person moves that link on the repository's settings page."
}

// LinkHere refuses a link of repo, which is linked to this thread's channel already.
func LinkHere(repo Repo) string {
	return repo.String() + " is linked to this channel already, so there is nothing to do."
}

// LinkStale refuses the Apply of a link whose repository's settings moved on to version n first.
func LinkStale(repo Repo, n int) string {
	return fmt.Sprintf("The settings of %s moved on to v%d since the agent proposed the link, so nothing changed. Drop this and ask the agent to propose the link again.", repo, n)
}

// LinkRemoved refuses the Apply again of a link whose repository's settings no longer name this thread's channel.
func LinkRemoved(repo Repo) string {
	return "The slack line that linked " + repo.String() + " to this channel is gone from its settings, so the link was removed and nothing was granted. Ask the agent to propose the link again."
}

// LinkLines are what the person reads of a link of repo beside its diff, whose slack line names the channel: the link,
// and what Apply gives the thread, the access prompts start with on repo.
func LinkLines(repo Repo, gained []ForgeGrant) []string {
	gives := "Apply also gives this thread " + accessWord(grantActions(gained)) + " access to " + repo.String() + ", the access prompts start with there."
	if len(grantActions(gained)) == 0 {
		gives = "The settings of " + repo.String() + " give prompts no access, so Apply gives this thread none there."
	}
	return []string{"Links " + repo.String() + " to this thread's Slack channel.", gives}
}

// LinkedLine is the sentence the agent is typed once a person applied its link of repo to channel as version n of the
// repository's settings, with gained, the access the thread holds there now.
func LinkedLine(repo Repo, channel string, n int, gained []ForgeGrant) string {
	head := fmt.Sprintf("Linked: %s is linked to Slack channel %s, saved as v%d of its settings.", repo, channel, n)
	if len(grantActions(gained)) == 0 {
		return head + " Its settings give prompts no access, so nothing was granted; propose GitHub access to " + repo.String() + " in task_spec to ask for it."
	}
	return head + " You may now check it out with forge_clone."
}

func grantActions(grants []ForgeGrant) []ForgeAction {
	var out []ForgeAction
	for _, g := range grants {
		out = append(out, g.Reach()...)
	}
	return out
}

// SlackChannel is the channel of a Slack thread's key, team/channel/root, and false for any other key.
func (k ThreadKey) SlackChannel() (string, bool) {
	parts := strings.Split(k.Ref, "/")
	if k.Surface != "slack" || len(parts) != 3 || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}
