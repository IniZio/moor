package conversation

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// SSHSession is one person's open ssh connection into a Box.
type SSHSession struct {
	Person domain.Person
	Name   string
	Box    domain.BoxName
	Since  time.Time
}

// SSHHere keeps, per held Box or task, the ssh connections open on this replica. Each ends in the replica that holds
// the Box's link, so the others have to ask it. The zero one is ready.
type SSHHere struct {
	mu   sync.Mutex
	open map[domain.TaskID]map[*SSHSession]struct{}
}

// Open records a connection under key and returns the func that ends it, which is safe to call again.
func (h *SSHHere) Open(key domain.TaskID, person domain.Person, name string, box domain.BoxName) func() {
	s := &SSHSession{Person: person, Name: name, Box: box, Since: time.Now()}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.open == nil {
		h.open = map[domain.TaskID]map[*SSHSession]struct{}{}
	}
	if h.open[key] == nil {
		h.open[key] = map[*SSHSession]struct{}{}
	}
	h.open[key][s] = struct{}{}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.open[key], s)
		if len(h.open[key]) == 0 {
			delete(h.open, key)
		}
	}
}

// List is the connections open under key, the oldest first.
func (h *SSHHere) List(key domain.TaskID) []SSHSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []SSHSession
	for s := range h.open[key] {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b SSHSession) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Person, b.Person), cmp.Compare(a.Box, b.Box))
	})
	return out
}
