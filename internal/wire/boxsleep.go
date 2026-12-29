package wire

// BoxSleep names the launch whose Box sleeps, or with no name every Box of it that runs. A launch older than the host's is
// left alone. The reply gives what each Box that slept still holds, in bytes.
type BoxSleep struct {
	Fence
	Name string `json:"name,omitempty"`
}

type BoxSleepReply struct {
	Boxes []BoxSlept `json:"boxes,omitempty"`
}

type BoxSlept struct {
	Name   string `json:"name,omitempty"`
	Memory uint64 `json:"memory"`
	Swap   uint64 `json:"swap"`
}
