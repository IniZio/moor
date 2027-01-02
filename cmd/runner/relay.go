//go:build !relay

package main

import "embed"

// relayFiles holds relaybin/ssh-relay once make relay-binary has built it. Its committed .gitignore keeps the folder
// embeddable without one, so every plain go build works.
//
//go:embed all:relaybin
var relayFiles embed.FS

// sshRelay is the ssh relay this runner copies into Boxes, empty when none was built, and every ssh is then plain.
func sshRelay() []byte {
	b, _ := relayFiles.ReadFile("relaybin/ssh-relay")
	return b
}
