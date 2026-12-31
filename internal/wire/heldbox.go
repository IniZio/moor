package wire

// ProtoBoxRepo is the first that reads BoxMake's Repo, Repos and Setup, so a Box made for a repository goes to no older runner.
const ProtoBoxRepo = ProtoClaim + 1

const KindBoxMake Kind = "box.make"

// BoxMake makes the Box a person holds, keyed by its fence: its Box proxy, relay and Box on networks and volumes of their
// own, with no desk, the Box from the Box image. Each of Repos is checked out at /workspace/<name> as a start in the Box
// checks it out, and Setup then runs in the tree of Repo; with no Repos the work tree is empty. A make of a Box the host
// has joins it.
type BoxMake struct {
	Fence
	Proxies ProxyAccess `json:"proxies"`
	Images  *Images     `json:"images,omitempty"`
	Repo    Repo        `json:"repo,omitzero"`
	Repos   []RepoStart `json:"repos,omitempty"`
	Setup   string      `json:"setup,omitempty"`
	// Git is the identity the trees of Repos get in their own git config, as a start's is.
	Git *GitIdentity `json:"git,omitempty"`
}

type BoxMakeReply struct{}
