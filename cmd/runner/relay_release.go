//go:build relay

package main

import _ "embed"

// A release builds with -tags relay, which does not compile without the relay.
//
//go:embed relaybin/ssh-relay
var relayBinary []byte

func sshRelay() []byte { return relayBinary }
