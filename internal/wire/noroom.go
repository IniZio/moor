package wire

import "strings"

const noRoom = "no node of the cluster has room for the pod: "

// NoRoom is a cluster runner's busy answer to a start whose pod no node takes, with the scheduler's words.
func NoRoom(why string) *Error { return &Error{Code: CodeBusy, Msg: noRoom + why} }

// IsNoRoom tells NoRoom from a runner that is busy for a moment, such as with its own update.
func (e *Error) IsNoRoom() bool { return e.Code == CodeBusy && strings.HasPrefix(e.Msg, noRoom) }
