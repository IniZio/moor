package wire

import "time"

// ModelLimitReport is the desk proxy telling the portal that the task's model host refused for a usage limit that
// lasts, or, with Cleared, that an answer came through again. Until is zero when the host gave no time.
type ModelLimitReport struct {
	Host    string    `json:"host"`
	Until   time.Time `json:"until,omitzero"`
	Cleared bool      `json:"cleared,omitempty"`
}
