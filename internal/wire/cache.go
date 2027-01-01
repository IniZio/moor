package wire

import "time"

// WarmState is a repository's warm state on one machine, as domain.WarmState says.
type WarmState struct {
	Key     string    `json:"key"`
	Image   string    `json:"image"`
	Volume  string    `json:"volume"`
	BuiltAt time.Time `json:"built_at"`
	Commit  string    `json:"commit"`
	// Output and ImageBytes come only in the answer to warm.build: the setup output's tail and the image's size.
	Output     string `json:"output,omitempty"`
	ImageBytes int64  `json:"image_bytes,omitempty"`
}

// WarmRemove asks for the warm states of Keys to go, image and golden volume each, unless a Box still runs from one.
// The runner also removes what a build that died left, whether Keys is empty or not.
type WarmRemove struct {
	Keys []string `json:"keys,omitempty"`
	// Known, when set, names every key the portal has a warm row for on the machine or a start under way holds. The
	// runner then also removes the warm states of every other key whose objects are older than domain.WarmKeepUnused and that
	// no container uses. Unset, the runner removes no state for want of a row. It goes to runners of ProtoWarmKnown on.
	Known *[]string `json:"known,omitempty"`
}

// ProtoWarmKnown is the first that reads WarmRemove.Known.
const ProtoWarmKnown = ProtoBoxRepo + 1

// WarmGone is a warm state the runner removed, with the bytes Docker gave for its image and its golden volume.
type WarmGone struct {
	Key         string `json:"key"`
	Image       string `json:"image,omitempty"`
	Volume      string `json:"volume,omitempty"`
	ImageBytes  int64  `json:"image_bytes"`
	VolumeBytes int64  `json:"volume_bytes"`
}

// WarmRemoveReply says which states went, which keys a Box still runs from, and the objects of dead builds that went.
type WarmRemoveReply struct {
	Gone      []WarmGone `json:"gone,omitempty"`
	Busy      []string   `json:"busy,omitempty"`
	Failed    []string   `json:"failed,omitempty"`
	Leftovers []string   `json:"leftovers,omitempty"`
}

type GitCacheList struct{}

// GitMirror is one repository's mirror on the runner's machine, as domain.MirrorRow says. Busy says a container
// mounts it, so a removal now would keep it.
type GitMirror struct {
	Repo             Repo      `json:"repo"`
	Branch           string    `json:"branch,omitempty"`
	Tip              string    `json:"tip,omitempty"`
	SizeBytes        int64     `json:"size_bytes"`
	Packs            int       `json:"packs"`
	FilledAt         time.Time `json:"filled_at"`
	RefreshedAt      time.Time `json:"refreshed_at"`
	FirstFillSeconds float64   `json:"first_fill_seconds,omitempty"`
	Failure          string    `json:"failure,omitempty"`
	Busy             bool      `json:"busy,omitempty"`
}

type GitCacheListReply struct {
	Mirrors []GitMirror `json:"mirrors,omitempty"`
}

// GitCacheRemove asks for the mirrors of Repos to go, except one a container mounts.
type GitCacheRemove struct {
	Repos []Repo `json:"repos"`
}

type GitCacheRemoveReply struct {
	Gone []Repo `json:"gone,omitempty"`
	Busy []Repo `json:"busy,omitempty"`
}
