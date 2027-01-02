package wire

import "regexp"

const KindBoxSSH Kind = "box.ssh"

// ProtoSSHResume is the first that reads BoxSSH.Resume.
const ProtoSSHResume = ProtoWarmKnown + 1

// BoxSSH joins the stream to the SSH server of the launch's running Box Name, main when it names none, once Key is
// among the Box's authorised keys. After the empty reply the stream carries the SSH connection's raw bytes both ways.
// With Resume the far end is the Box's ssh relay, which writes resume.Banner first and keeps the session across cuts, or
// the SSH server itself when the runner can run no relay there. A peer decodes strictly, so Resume goes only to a runner
// of ProtoSSHResume or newer.
type BoxSSH struct {
	Fence
	Name   string `json:"name,omitempty"`
	Key    string `json:"key"`
	Resume bool   `json:"resume,omitempty"`
}

var sshKey = regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/]+={0,2}$`)

// SSHKey is true for an ed25519 public key as one authorised-keys line with no options and no comment.
func SSHKey(s string) bool { return sshKey.MatchString(s) }
