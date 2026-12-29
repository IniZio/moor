package docker

import "testing"

func TestAScreenThatFailsSaysX11vncsLineNotSocats(t *testing.T) {
	stderr := "2026/12/29 06:54:08 socat[1923] W waitpid(): child 1929 exited with status 1\n\n" +
		"29/12/2026 06:54:08 ***************************************\n29/12/2026 06:54:08 *** XOpenDisplay failed (:0)\n"
	if got := firstOf(stderr, ""); got != "XOpenDisplay failed (:0)" {
		t.Errorf("the reason is %q, want x11vnc's line", got)
	}
}
