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
			return &wire.Error{Code: wire.CodeBusy, Msg: "no node of the cluster has room for the task's pod: " + st.pod.NoNode}
		case time.Now().After(end), time.Since(began) < podRoomCheck/2:
			return err //nolint:wrapcheck // ensure names the pod
		}
	}
}
