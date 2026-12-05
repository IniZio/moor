package wire

// WarmBuild asks for the warm state of Key: a clean Box checks out Commit, applies the patches and runs Setup. Task
// names the build to the Box egress proxy. The answer is WarmBuildReply, or the failing step's last lines. Dir is the
// work tree's directory below /workspace, sent from ProtoPrefetch on.
type WarmBuild struct {
	Key           string      `json:"key"`
	Task          string      `json:"task"`
	Repo          Repo        `json:"repo"`
	Commit        string      `json:"commit"`
	Setup         string      `json:"setup,omitempty"`
	Patches       []Patch     `json:"patches,omitempty"`
	Proxies       ProxyAccess `json:"proxies"`
	Images        *Images     `json:"images,omitempty"`
	BudgetSeconds int64       `json:"budget"`
	Dir           string      `json:"dir,omitempty"`
}

type Patch struct {
	Name string `json:"name"`
	Diff string `json:"diff"`
}

type WarmBuildReply struct {
	State WarmState `json:"state"`
}
