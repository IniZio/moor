package domain

// heldStep is the room each claim or give-back of a held Box leaves for a version of the policy its proxy is served.
const heldStep = 1 << 20

// PromptTask is the task a person's prompt on b's repository would be, with no prompt and the access repos: what b
// checks out, sets up and reaches while no task works in it. A Box with no repository is one with the zero Repo.
func (b Box) PromptTask(repos []TaskRepo) Task {
	return Task{ID: b.Key, Repo: b.Repo, StartedBy: b.Owner, State: Running, Repos: repos}
}

// HeldVersion is the settings or spec version v of each policy b's proxy is served. A proxy keeps one only when
// neither falls, so each rises at each claim and give-back (Holds), with v, and to the top of its step once the task no
// longer works, so the narrow policy takes effect then rather than at the give-back.
func (b Box) HeldVersion(v int, works bool) int {
	base := int(b.Holds) * heldStep
	if b.Task != "" && !works {
		return base + heldStep - 1
	}
	return base + min(max(v, 0), heldStep-2)
}
