package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// sshLink keeps the box.ssh ops it is asked, and refuses box.ssh and box.exec into a paused Box as a runner does.
type sshLink struct {
	*fakeLink
	sshs []wire.BoxSSH
	// refuse, when set, answers box.ssh, as a host that finds the Box not running does.
	refuse *wire.Error
}

func (l *sshLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	task := ""
	switch s := body.(type) {
	case wire.BoxSSH:
		l.mu.Lock()
		l.sshs = append(l.sshs, s)
		l.mu.Unlock()
		task = s.Task
		if l.refuse != nil {
			return nil, l.refuse
		}
	case wire.BoxExec:
		task = s.Task
	}
	if task != "" && l.boxState(task) == "paused" {
		return nil, &wire.Error{Code: wire.CodeRefused, Msg: wire.BoxAsleep(string(domain.MainBox))}
	}
	return l.fakeLink.Open(ctx, op, body, out)
}

const heldKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

func TestNoBoxIsMadeWithANameSSHReadsAsATasksBox(t *testing.T) {
	k, l := makeRig(t, 2, wire.ProtoHeldBox)
	for _, name := range []string{"t12", "t12-web"} {
		if _, err := k.h.c.MakeBox(context.Background(), "kai", name); !errors.Is(err, domain.ErrTaskSSHName) {
			t.Fatalf("make Box %s: %v, want the task ssh name refusal", name, err)
		}
	}
	if all, _ := k.mem.AllBoxes(context.Background()); len(all) != 0 || len(l.makes) != 0 {
		t.Fatalf("refused names left %d rows and %d box.make", len(all), len(l.makes))
	}
}

func TestSSHIntoARunningHeldBoxOpensBoxSSHOnItsHostForItsOneLaunch(t *testing.T) {
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	l := &sshLink{fakeLink: k.link}
	k.h.link = l
	t.Cleanup(k.h.c.hold(k.h))
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	if _, here, err := k.h.c.TermHolder(context.Background(), b.Key); err != nil || !here {
		t.Fatalf("the held Box's link: here %v, %v, want here", here, err)
	}
	st, err := k.h.c.BoxSSH(context.Background(), b.Key, domain.MainBox, heldKey, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	want := wire.BoxSSH{Fence: heldFence(b.Key), Key: heldKey}
	if len(l.sshs) != 1 || l.sshs[0] != want {
		t.Fatalf("box.ssh sent %+v, want %+v", l.sshs, want)
	}
}

// A runner decodes strictly, so one before ProtoSSHResume is asked for a plain connection, which the client takes.
func TestOnlyARunnerThatReadsResumeIsAskedToResume(t *testing.T) {
	for proto, want := range map[int]bool{wire.ProtoWarmKnown: false, wire.ProtoSSHResume: true} {
		k, _ := makeRig(t, 2, proto)
		l := &sshLink{fakeLink: k.link}
		k.h.link = l
		t.Cleanup(k.h.c.hold(k.h))
		b := k.holdBox("api", domain.HeldBoxRunning, "")
		st, err := k.h.c.BoxSSH(context.Background(), b.Key, domain.MainBox, heldKey, true)
		if err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
		if len(l.sshs) != 1 || l.sshs[0].Resume != want {
			t.Errorf("a runner of protocol %d was sent %+v, want resume %v", proto, l.sshs, want)
		}
	}
}

func TestAHeldBoxThatDoesNotRunHasNoSSH(t *testing.T) {
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	l := &sshLink{fakeLink: k.link}
	k.h.link = l
	t.Cleanup(k.h.c.hold(k.h))
	b := k.holdBox("api", domain.HeldBoxAsleep, "")
	if _, err := k.h.c.BoxSSH(context.Background(), b.Key, domain.MainBox, heldKey, false); !errors.Is(err, domain.ErrNoSession) || len(l.sshs) != 0 {
		t.Fatalf("ssh into an asleep held Box: %v, %d box.ssh, want no session and none sent", err, len(l.sshs))
	}
}
