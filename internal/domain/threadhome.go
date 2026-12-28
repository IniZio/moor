package domain

import (
	"slices"
	"strconv"
	"strings"
)

// NoRepoSpecHere refuses a repo_spec proposal from a task with no repository of its own, which has no settings to change.
const NoRepoSpecHere = "This task has no repository of its own, so propose target home, settings or task_spec, and propose a repository's settings from a task on that repository."

// AmongGrants are the grants a task with no repository of its own takes on repo, from what repo's settings give prompts:
// each grant on "." named for repo, read when they set none, and none when they give nothing.
func AmongGrants(repo Repo, prompts []ForgeGrant) []ForgeGrant {
	if len(prompts) == 0 {
		return []ForgeGrant{{Repo: repo, Actions: []ForgeAction{ForgeRead}}}
	}
	var out []ForgeGrant
	for _, g := range prompts {
		if g.Here && len(g.Reach()) > 0 {
			g.Here, g.Repo = false, repo
			out = append(out, g)
		}
	}
	return out
}

// amongMax is how many repositories AmongText lists, as many as the card that asks which offers.
const amongMax = 40

// AmongText is what a task with no repository of its own is told after the person's words: each repository it may
// reach with the access it starts with there in a word, and how to begin.
func AmongText(access []StartAccess) string {
	lines := []string{"This thread has no repository of its own. The channel names these, each with the access you start with:"}
	for i, a := range access {
		if i == amongMax {
			lines = append(lines, "- and "+strconv.Itoa(len(access)-amongMax)+" more")
			break
		}
		lines = append(lines, "- "+a.Repo.String()+": "+accessWord(a.Actions))
	}
	lines = append(lines, "You have no checkout yet. Call forge_clone with the repository the work needs. Its answer says where the checkout is.",
		"If it is unclear which, ask the person in this thread in words.", LinkPrompt)
	return strings.Join(lines, "\n")
}

// NoChannelText is what a task started in a channel no repository names is told after the person's words: the channel is
// linked to no repository and the task has no GitHub access, which repositories have settings in moor, and how a person
// links one. With none it says so, and that any repository the person names may still be proposed.
func NoChannelText(known []Repo) string {
	lines := []string{"This thread has no repository of its own. This channel is linked to no repository, so you have no GitHub access."}
	if len(known) > 0 {
		lines = append(lines, "These repositories have settings in moor:")
	} else {
		lines = append(lines, "No repository has settings in moor yet. You may still propose any repository the person names.")
	}
	for i, r := range known {
		if i == amongMax {
			lines = append(lines, "- and "+strconv.Itoa(len(known)-amongMax)+" more")
			break
		}
		lines = append(lines, "- "+r.String())
	}
	lines = append(lines, "If the work needs one, ask the person in this thread which.", LinkPrompt)
	return strings.Join(lines, "\n")
}

// accessWord is the access actions give in a word: none, read, or write for anything past read.
func accessWord(actions []ForgeAction) string {
	switch {
	case len(actions) == 0:
		return "none"
	case slices.ContainsFunc(actions, func(a ForgeAction) bool { return a != ForgeRead }):
		return "write"
	}
	return "read"
}
