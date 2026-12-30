package wire_test

import (
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestProtoBoxSSHComesAfterBoxSleepAndIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoBoxSSH != wire.ProtoBoxSleep+1 || wire.Proto != wire.ProtoBoxSSH {
		t.Fatalf("ProtoBoxSSH is %d and Proto %d, want %d for both", wire.ProtoBoxSSH, wire.Proto, wire.ProtoBoxSleep+1)
	}
}

// Only a bare ed25519 key goes into a Box's authorised keys: no options, no comment, no second line.
func TestAnSSHKeyIsOneBareEd25519Key(t *testing.T) {
	const k = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	if !wire.SSHKey(k) {
		t.Fatalf("%q is refused", k)
	}
	for _, bad := range []string{"", k + " me@laptop", "command=\"sh\" " + k, k + "\n" + k, "ssh-rsa AAAAB3NzaC1yc2E"} {
		if wire.SSHKey(bad) {
			t.Errorf("%q is taken", bad)
		}
	}
}
