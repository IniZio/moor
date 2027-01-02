package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/runner"
)

// Lookup is the tasks in the one pod that task runs in, and none when it finds no such pod.
func (p *podHost) Lookup(ctx context.Context, task string) ([]runner.Held, error) {
	all, order, err := p.states(ctx, "moor.product="+p.prefix+",moor.task="+p.route(task))
	if err != nil {
		return nil, fmt.Errorf("look up %s: %w", task, err)
	}
	return p.heldIn(ctx, all, order)
}
