package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestBoxSSHJoinsTheRelayOnlyWhenTheOpAsksToResume(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	for _, resume := range []bool{false, true} {
		st, err := s.Open(g.ctx, wire.KindBoxSSH, wire.BoxSSH{Fence: start.Fence, Name: "web", Key: testSSHKey, Resume: resume}, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
	}
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	if !slices.Equal(g.host.sshResumes, []bool{false, true}) {
		t.Fatalf("the host was asked to resume %v, want false then true", g.host.sshResumes)
	}
}
