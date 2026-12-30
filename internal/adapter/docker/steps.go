package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// step is one piece of work in a start: it runs once every step it needs has ended well.
type step struct {
	name  string
	needs []string
	run   func(ctx context.Context) error
}

// runSteps runs each step as soon as the steps it needs have ended, so steps that need nothing from each other run at the
// same time. The first step to fail, or the end of ctx, stops every step that has not begun; the steps under way end
// by themselves, and ctx stops their commands. runSteps returns when every step has ended or been left out, with the
// first error, so what a failed start made is all there before it is removed.
func runSteps(ctx context.Context, steps []step) error {
	done, err := gates(steps)
	if err != nil {
		return err
	}
	var (
		wg sync.WaitGroup
		g  firstError
	)
	for _, s := range steps {
		wg.Go(func() {
			defer close(done[s.name])
			g.runAfter(ctx, s, done)
		})
	}
	wg.Wait()
	return g.err
}

// gates gives each step a channel that closes when the step has ended or been left out, and fails for a step that needs
// one that is no step.
func gates(steps []step) (map[string]chan struct{}, error) {
	done := make(map[string]chan struct{}, len(steps))
	for _, s := range steps {
		done[s.name] = make(chan struct{})
	}
	for _, s := range steps {
		for _, n := range s.needs {
			if done[n] == nil {
				return nil, fmt.Errorf("docker: step %s needs %s, which is no step", s.name, n)
			}
		}
	}
	return done, nil
}

// firstError is the first failure of a set of steps.
type firstError struct {
	mu  sync.Mutex
	err error
}

func (f *firstError) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.err = err
	}
}

func (f *firstError) failed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err != nil
}

// runAfter runs s once the steps it needs have ended, unless one has failed or ctx has ended.
func (f *firstError) runAfter(ctx context.Context, s step, done map[string]chan struct{}) {
	for _, n := range s.needs {
		<-done[n]
	}
	if err := ctx.Err(); err != nil {
		f.fail(err)
	}
	if f.failed() {
		return
	}
	if err := s.run(ctx); err != nil {
		f.fail(err)
	}
}

// startAfter are the parts whose start comes before a part's, by kind: a proxy starts before what dials it, the relay
// and the Box with it, since the proxy writes the certificate the Box trusts and the Box's traffic goes through the relay
// and the proxy. The desk starts after its own proxy. The two proxies need nothing from each other, so the desk's side
// starts beside the Box's.
var startAfter = map[Part][]Part{
	Relay: {BoxProxy},
	Box:   {BoxProxy, Relay},
	Desk:  {DeskProxy},
}

// trustedCA is the proxy whose certificate a part trusts, by kind. Docker fills a volume that is empty when a container
// that mounts it is made with what the image holds at the mount point, and takes the owner of the directory with it, so
// a Box or desk made before its proxy wrote the certificate would hand the volume back to root, and the proxy could not
// write it.
var trustedCA = map[Part]Part{Box: BoxProxy, Desk: DeskProxy}

// startOf is the name of the step that starts p.
func startOf(p Part) string { return string(p) + " start" }

// upstreamStarts are the steps that start the parts among ps that must start before p.
func upstreamStarts(ps []Part, p Part) []string {
	var out []string
	for _, q := range startAfter[kind(p)] {
		if slices.Contains(ps, q) {
			out = append(out, startOf(q))
		}
	}
	return out
}

// startStep starts the container name of the part p once the steps it needs, and the starts of its upstream parts
// among ps, have ended: docker start returns once the container's process runs, so a part that dials another waits for
// the upstream's start and not for its probe, as the Box waits for the certificate itself, see box-entry.sh.
func (d *Docker) startStep(ps []Part, p Part, name string, needs ...string) step {
	return step{name: startOf(p), needs: append(needs, upstreamStarts(ps, p)...), run: func(ctx context.Context) error {
		if _, err := d.run(ctx, "start", name); err != nil {
			return fmt.Errorf("the %s container would not start: %w", p, err)
		}
		return nil
	}}
}

// certificateOf is the name of the step that waits for the proxy q to write the certificate its clients trust.
func certificateOf(q Part) string { return string(q) + " certificate" }

// certificateProbe is what a proxy answers once it has written both files of its certificate.
const certificateProbe = "test -f /ca/ca.crt -a -f /ca/bundle.pem"

// partSteps are the steps that replace each stale part: clear the old container and, for the Box, prepare it; make the
// new one once the proxy it trusts has written its certificate; start it after the setup of the volumes, which gives them
// to the agent and the proxies' certificate volumes to the proxies' user, and after the starts of the parts it dials.
// The Box's side and the desk's side need nothing from each other.
func (d *Docker) partSteps(s Spec, stale []Part, l *layout) []step {
	var steps []step
	for _, p := range stale {
		steps = append(steps, d.madeSteps(stale, p, l)...)
		steps = append(steps, d.startStep(stale, p, d.name(s.Key.Task, string(p)), madeOf(p), "setup"))
		if slices.Contains([]Part{BoxProxy, DeskProxy}, p) {
			steps = append(steps, d.certificateStep(s, p))
		}
	}
	return steps
}

func madeOf(p Part) string { return string(p) + " made" }

// madeSteps clear the old container of p and make the new one, after the certificate it trusts when that proxy is among
// the stale parts.
func (d *Docker) madeSteps(stale []Part, p Part, l *layout) []step {
	var own layout
	cleared := string(p) + " cleared"
	needs := []string{cleared}
	if q := trustedCA[kind(p)]; slices.Contains(stale, q) {
		needs = append(needs, certificateOf(q))
	}
	return []step{
		{name: cleared, needs: []string{"networks", "volumes"}, run: func(ctx context.Context) (err error) {
			if own, err = d.clearPart(ctx, *l, p); err != nil {
				return fmt.Errorf("the %s container would not be made: %w", p, err)
			}
			return nil
		}},
		{name: madeOf(p), needs: needs, run: func(ctx context.Context) error {
			if err := d.create(ctx, own, p); err != nil {
				return fmt.Errorf("the %s container would not be made: %w", p, err)
			}
			return nil
		}},
	}
}

// certificateStep waits for the started proxy p to write its certificate.
func (d *Docker) certificateStep(s Spec, p Part) step {
	return step{name: certificateOf(p), needs: []string{startOf(p)}, run: func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		return d.waitPart(ctx, d.name(s.Key.Task, string(p)), strings.Fields(certificateProbe))
	}}
}
