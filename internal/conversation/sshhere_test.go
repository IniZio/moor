package conversation

import "testing"

func TestSSHHereListsOpenConnectionsUntilTheyClose(t *testing.T) {
	var h SSHHere
	closeA := h.Open("box-1", "kai@example.com", "Kai", "main")
	closeB := h.Open("box-1", "mia@example.com", "Mia", "main")
	h.Open("box-2", "kai@example.com", "Kai", "main")
	if got := h.List("box-1"); len(got) != 2 || got[0].Name != "Kai" || got[1].Name != "Mia" {
		t.Fatalf("box-1 lists %+v, want Kai then Mia", got)
	}
	closeA()
	closeA()
	if got := h.List("box-1"); len(got) != 1 || got[0].Name != "Mia" {
		t.Fatalf("after Kai closed, box-1 lists %+v", got)
	}
	closeB()
	if got := h.List("box-1"); len(got) != 0 {
		t.Fatalf("after both closed, box-1 lists %+v", got)
	}
	if got := h.List("box-2"); len(got) != 1 {
		t.Fatalf("box-2 lists %+v, want one", got)
	}
}
