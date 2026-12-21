package machine

import "testing"

func TestAHeldTaskNamesTheMachineAsThePersonNamedIt(t *testing.T) {
	for _, c := range []struct {
		short func(*keepRig)
		want  string
	}{
		{func(k *keepRig) { k.link.cpu = procs(1) }, "queued for processors: engine-03 has under 2 processors free"},
		{func(k *keepRig) { k.link.mem = 2 << 30 }, "queued for memory: engine-03 has under 4 GiB available"},
	} {
		k := memRig(t)
		k.h.c.cfg.Store = readStore{mem: k.mem, name: "engine-03"}
		c.short(k)
		k.place()
		if got := k.noteTexts("t1"); len(got) != 1 || got[0] != c.want {
			t.Fatalf("the held task's notes are %q, want %q", got, c.want)
		}
	}
}

func TestAHeldTaskNamesAMachineWithNoNameByItsID(t *testing.T) {
	k := memRig(t)
	k.link.cpu = procs(1)
	k.place()
	if got := k.noteTexts("t1"); len(got) != 1 || got[0] != "queued for processors: r1 has under 2 processors free" {
		t.Fatalf("the held task's notes are %q", got)
	}
}
