package wire

// RunnerReport asks the runner for its host's MemAvailable, in bytes, and the processors a task could get, which
// RunnerReportReply holds.
type RunnerReport struct{}

type RunnerReportReply struct {
	MemAvailable uint64 `json:"mem_available"`
	// CPUFree is the processors a normal-priority task could get over the runner's last sample interval. Nil is not
	// known, from a runner before the field or one with fewer than two samples; it is not zero free.
	CPUFree *float64 `json:"cpu_free,omitempty"`
	// SwapFree is the host's SwapFree in bytes. Nil is not known; a host with no swap says zero.
	SwapFree *uint64 `json:"swap_free,omitempty"`
}
