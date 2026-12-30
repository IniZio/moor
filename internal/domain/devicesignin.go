package domain

import (
	"errors"
	"time"
)

// DeviceSignIn is a command line's sign-in that a person approves on the portal itself: the code they type, the hash
// of the code the command polls with, what the command says it is, and the decision once there is one.
type DeviceSignIn struct {
	UserCode         string
	DeviceHash       []byte
	Name             string
	Started, Expires time.Time
	Decision         DeviceDecision
	Person           Person
	For              ApprovalFor
}

// ApprovalFor is what an approval lets its command do once approved: act as the person, or add a host as theirs.
type ApprovalFor string

const (
	ApprovalSignIn ApprovalFor = ""
	ApprovalHost   ApprovalFor = "host"
)

type DeviceDecision string

const (
	DevicePending  DeviceDecision = ""
	DeviceApproved DeviceDecision = "approved"
	DeviceRefused  DeviceDecision = "refused"
)

func (d DeviceSignIn) ShownCode() string {
	if len(d.UserCode) != 8 {
		return d.UserCode
	}
	return d.UserCode[:4] + "-" + d.UserCode[4:]
}

var ErrDeviceRefused = errors.New("the device sign-in was refused")
