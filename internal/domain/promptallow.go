package domain

import (
	"fmt"
	"slices"
	"strings"
)

// AllowPromptsAnswer settles a live prompt task's proposal of its own stored prompt as Apply does, and adds the GitHub
// access the task then holds on its repository to what new prompts there start with.
const AllowPromptsAnswer = "Allow for prompts here"

// AllowPromptsOnly is why Allow for prompts here is refused on a proposal it is not offered for.
const AllowPromptsOnly = AllowPromptsAnswer + " is only for a running prompt that proposes more GitHub access on its own repository"

// Applied tells whether a person applied the ask's proposal, with Apply or with Allow for prompts here.
func (a Ask) Applied() bool { return a.Answer == ApplyAnswer || a.Answer == AllowPromptsAnswer }

// PromptsAdded is the GitHub access applying c, a proposal that moves t's grants by changes, adds on t's own repository,
// and whether Allow for prompts here is offered for it: on a live prompt task no Try measures, for its own stored
// prompt, whose changes add plain actions on its own repository alone, with no push to the default branch.
func PromptsAdded(t Task, c SpecChange, changes []GrantChange) ([]ForgeAction, bool) {
	if !t.State.Live() || t.Measured() || c.File != OwnSpecFile(t.ID) {
		return nil, false
	}
	var added []ForgeAction
	for _, ch := range changes {
		switch {
		case len(ch.Added)+len(ch.AddedPaths)+len(ch.AddedPushes) == 0:
		case !sameRepo(ch.Repo, t.Repo) || len(ch.AddedPaths)+len(ch.AddedPushes) > 0:
			return nil, false
		default:
			added = ch.Added
		}
	}
	return added, len(added) > 0
}

// With is what prompts start with once actions are added to p: what p gives, read when it sets none, then each action
// it lacks.
func (p RepoPrompts) With(actions []ForgeAction) []ForgeAction {
	out := []ForgeAction{ForgeRead}
	if len(p.Forge) > 0 {
		out = slices.Clone(p.Forge[0].Actions)
	}
	for _, a := range actions {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// Rules are the push rules p starts prompts with, which Allow for prompts here keeps.
func (p RepoPrompts) Rules() []PushRule {
	if len(p.Forge) == 0 {
		return nil
	}
	return p.Forge[0].Pushes
}

// PromptsAlso is the line of a proposal's card that says what Allow for prompts here adds besides Apply.
func PromptsAlso(repo Repo, added []ForgeAction) string {
	return "Also lets every new prompt on " + shownRepo(repo) + " start with " + actionList(added) + "."
}

// PromptsAllowed is the decision of Allow for prompts here that applied the task's version n and saved version saved of
// repo's settings, where prompts now start with actions.
func PromptsAllowed(n int, repo Repo, actions []ForgeAction, saved int) string {
	words := make([]string, len(actions))
	for i, a := range actions {
		words[i] = string(a)
	}
	return fmt.Sprintf("Applied v%d here. Prompts on %s now start with %s (settings version %d).", n, shownRepo(repo), strings.Join(words, ", "), saved)
}

// PromptsMoved is the decision of Allow for prompts here that applied the task's version n and left repo's settings,
// which moved on to version newest while the person decided.
func PromptsMoved(n int, repo Repo, newest int) string {
	return fmt.Sprintf("Applied v%d here. The settings of %s moved on to version %d meanwhile, so they were left as they are. Set what prompts start with on Repositories.", n, shownRepo(repo), newest)
}

// PromptsUnchanged is the decision of Allow for prompts here that applied the task's version n and could not save repo's
// settings, for why.
func PromptsUnchanged(n int, repo Repo, why string) string {
	return fmt.Sprintf("Applied v%d here. The settings of %s were not changed: %s.", n, shownRepo(repo), strings.TrimSuffix(why, "."))
}
