package main

import (
	"context"
	"errors"
	"time"

	"github.com/IniZio/moor/internal/adapter/kube"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// podRoomCheck is how often that wait reads whether a node has room for the pod.
const podRoomCheck = 10 * time.Second

// waitReady waits for the pod of s. One no node has room for answers busy with a note that says so, so the portal keeps
// the task waiting and sends the launch again, which finds the pod.
func (p *podHost) waitReady(ctx context.Context, s kube.PodSpec, note func(phase, detail string)) error {
	for end := time.Now().Add(podReadyWait); ; {
		began := time.Now()
		err := p.k.WaitReady(ctx, s.Name(), podRoomCheck)
		if err == nil || ctx.Err() != nil {
			return err //nolint:wrapcheck // ensure names the pod
		}
		st, stErr := p.state(ctx, s.Task)
		switch {
		case stErr != nil:
			return errors.Join(err, stErr)
		case st.pod != nil && st.pod.NoNode != "":
			if note != nil {
				note(domain.PhaseQueuedForMachine, "waits for room in the cluster: "+st.pod.NoNode)
			}
			return wire.NoRoom(st.pod.NoNode)
		case time.Now().After(end), time.Since(began) < podRoomCheck/2:
			return err //nolint:wrapcheck // ensure names the pod
		}
	}
}

// unlessNoRoom gives err back, and when it says no node has room for the pod a wake made, removes that pod again. A node
// may take it later, when nobody waits for the Box any more, and it would hold the memory with no Box running.
func (p *podHost) unlessNoRoom(ctx context.Context, f wire.Fence, err error) error {
	var we *wire.Error
	if !errors.As(err, &we) || !we.IsNoRoom() {
		return err
	}
	st, stErr := p.state(ctx, f.Task)
	if stErr != nil {
		return errors.Join(err, stErr)
	}
	name := p.spec(f).Name()
	return errors.Join(err, p.markDown(ctx, st, name), p.k.Delete(ctx, "pod", name))
}
