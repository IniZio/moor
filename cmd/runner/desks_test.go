package main

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/IniZio/moor/internal/adapter/herdr/herdrtest"
)

// desks is one fake herdr-core per task, as each task's desk runs its own. stopped holds the core a stopped desk
// brings up once it starts again; until then the desk answers no connection.
type desks struct {
	mu      sync.Mutex
	cores   map[string]*herdrtest.Core
	stopped map[string]*herdrtest.Core
}

func (d *desks) core(task string) *herdrtest.Core {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.cores[task]
	if c == nil {
		c = herdrtest.New()
		d.cores[task] = c
	}
	return c
}

func (d *desks) connect(_ context.Context, task string) (io.ReadWriteCloser, error) {
	d.mu.Lock()
	down := d.stopped[task] != nil
	d.mu.Unlock()
	if down {
		return nil, errors.New("fake desk: the desk is not running")
	}
	return d.core(task).Connect(), nil
}
