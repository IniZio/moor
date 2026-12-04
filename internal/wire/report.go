package wire

// RunnerReport asks the runner for its host's MemAvailable, in bytes, which RunnerReportReply holds.
type RunnerReport struct{}

type RunnerReportReply struct {
	MemAvailable uint64 `json:"mem_available"`
}
