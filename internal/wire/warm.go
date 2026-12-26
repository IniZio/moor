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
	// BoxEnv are the variables the settings give a task's Box on the repository, so the state's record holds what a
	// task's Box has. Only a runner of ProtoWarmEnv or newer reads it.
	BoxEnv []EnvVar `json:"box_env,omitempty"`
}

type Patch struct {
	Name string `json:"name"`
	Diff string `json:"diff"`
}

type WarmBuildReply struct {
	State WarmState `json:"state"`
}

// WarmSave asks for the state of the launch's main Box to be saved under Key: the Box stops, its state is copied, and it
// starts again. The portal sends it again until it is answered, so a save under way is joined, one that died is made
// anew, and a key saved already is answered from what it left. Dir is the work tree below /workspace, and EtcHosts the
// names the Box gets as it starts again.
type WarmSave struct {
	Fence
	Key      string    `json:"key"`
	Dir      string    `json:"dir,omitempty"`
	EtcHosts []EtcHost `json:"etc_hosts,omitempty"`
}

type WarmSaveReply struct {
	State WarmState `json:"state"`
}

// WarmCheck asks for the setup line of Spec to run in a Box of its own from the state saved under Key, as it runs for a
// later task. It is sent again as WarmSave is. The runner removes a state whose check failed, as the portal offers it
// to no task.
type WarmCheck struct {
	Fence
	Key  string  `json:"key"`
	Spec BoxSpec `json:"spec"`
}

// WarmCheckReply is the tail of the setup output, and in SetupFailed why setup failed, empty when it worked.
type WarmCheckReply struct {
	Output      string `json:"output,omitempty"`
	SetupFailed string `json:"setup_failed,omitempty"`
}
