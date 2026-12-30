package domain

// heldStep is the room each claim or give-back of a held Box leaves for the spec version of the task working in it.
const heldStep = 1 << 20

// HeldSpecVersion is the spec version of each policy b's proxy is served. A proxy keeps a policy only when this does
// not fall, so it rises at each claim and give-back (Holds), at each Apply of the working task's spec, and to the top
// of its step once that task no longer works, so the narrow policy takes effect then rather than at the give-back.
func (b Box) HeldSpecVersion(spec int, works bool) int {
	v := int(b.Holds) * heldStep
	switch {
	case b.Task == "":
		return v
	case works:
		return v + min(max(spec, 0), heldStep-2)
	default:
		return v + heldStep - 1
	}
}
