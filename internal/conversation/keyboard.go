package conversation

import (
	"slices"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// Notice tells a viewer who has the keyboard.
type Notice struct {
	Seat     string   `json:"seat"`
	Holder   string   `json:"holder"`
	Watchers []string `json:"watchers"`
}

// The seats a viewer takes: the one who steers has the keyboard, and the others watch.
const (
	SeatSteer = "steer"
	SeatWatch = "watch"
)

// Viewer is one terminal connection on this replica. Notices holds the newest notice only. Dropped
// closes when another connection takes the seat from it.
type Viewer struct {
	Notices chan Notice
	Dropped chan struct{}
	person  domain.Person
	name    string
}

// Keyboard keeps, per task, the terminal connections on this replica, the one that holds the steering seat, and
// whether a person is in the middle of a line. Every connection of a task meets here, since each reaches the replica
// that holds the machine's link. The nil one has nobody at it.
type Keyboard struct {
	mu     sync.Mutex
	rooms  map[domain.TaskID]*room
	typing typing
}

type room struct {
	holder  *Viewer
	viewers []*Viewer
}

// Join adds a connection. One that steers takes the seat, and the one that had it is dropped.
func (k *Keyboard) Join(id domain.TaskID, person domain.Person, name string, steer bool) *Viewer {
	v := &Viewer{person: person, name: name, Notices: make(chan Notice, 1), Dropped: make(chan struct{})}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.rooms == nil {
		k.rooms = map[domain.TaskID]*room{}
	}
	r := k.rooms[id]
	if r == nil {
		r = &room{}
		k.rooms[id] = r
	}
	r.viewers = append(r.viewers, v)
	if steer {
		if r.holder != nil {
			close(r.holder.Dropped)
		}
		r.holder = v
	}
	r.tell()
	return v
}

// leave drops a connection, and says whether it held the seat, which nobody holds now and nobody types from.
func (k *Keyboard) leave(id domain.TaskID, v *Viewer) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	r := k.rooms[id]
	r.viewers = slices.DeleteFunc(r.viewers, func(o *Viewer) bool { return o == v })
	freed := r.holder == v
	if freed {
		r.holder = nil
		k.typing.done(id)
	}
	if len(r.viewers) == 0 {
		delete(k.rooms, id)
		return freed
	}
	r.tell()
	return freed
}

// Steering is whether v holds the seat.
func (k *Keyboard) Steering(id domain.TaskID, v *Viewer) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	r := k.rooms[id]
	return r != nil && r.holder == v
}

// Holder is the person who holds the seat and the name they show by, empty when nobody does.
func (k *Keyboard) Holder(id domain.TaskID) (domain.Person, string) {
	if k == nil {
		return "", ""
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if r := k.rooms[id]; r != nil && r.holder != nil {
		return r.holder.person, r.holder.name
	}
	return "", ""
}

// tell sends every connection the seat as it now stands, replacing a notice it has not read yet.
func (r *room) tell() {
	n := Notice{Watchers: []string{}}
	if r.holder != nil {
		n.Holder = r.holder.name
	}
	for _, v := range r.viewers {
		if v != r.holder && !slices.Contains(n.Watchers, v.name) {
			n.Watchers = append(n.Watchers, v.name)
		}
	}
	for _, v := range r.viewers {
		n.Seat = SeatWatch
		if v == r.holder {
			n.Seat = SeatSteer
		}
		select {
		case <-v.Notices:
		default:
		}
		v.Notices <- n
	}
}
