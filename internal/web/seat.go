package web

import (
	"slices"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// seatNotice is the text message that tells a viewer who has the keyboard.
type seatNotice struct {
	Seat     string   `json:"seat"`
	Holder   string   `json:"holder"`
	Watchers []string `json:"watchers"`
}

const (
	seatSteer = "steer"
	seatWatch = "watch"
)

// viewer is one terminal connection on this replica. notices holds the newest notice only. dropped
// closes when another connection takes the seat from it.
type viewer struct {
	person  domain.Person
	name    string
	notices chan seatNotice
	dropped chan struct{}
}

// seats keeps, per task, the connections on this replica and the one that holds the steering seat.
// Every connection of a task meets here, since each reaches the replica that holds the machine's link.
type seats struct {
	mu    sync.Mutex
	rooms map[domain.TaskID]*room
}

type room struct {
	holder  *viewer
	viewers []*viewer
}

// Keyboards is who holds the keyboard of each task's terminal on this replica, shared with what types without a person.
type Keyboards struct{ seats seats }

// Holder is the person who holds the keyboard of task id and the name they show by, empty when nobody does.
func (k *Keyboards) Holder(id domain.TaskID) (domain.Person, string) { return k.seats.holder(id) }

// join adds a connection. One that steers takes the seat, and the one that had it is dropped.
func (s *seats) join(id domain.TaskID, person domain.Person, name string, steer bool) *viewer {
	v := &viewer{person: person, name: name, notices: make(chan seatNotice, 1), dropped: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rooms == nil {
		s.rooms = map[domain.TaskID]*room{}
	}
	r := s.rooms[id]
	if r == nil {
		r = &room{}
		s.rooms[id] = r
	}
	r.viewers = append(r.viewers, v)
	if steer {
		if r.holder != nil {
			close(r.holder.dropped)
		}
		r.holder = v
	}
	r.tell()
	return v
}

// leave drops a connection, and says whether it held the seat, which nobody holds now.
func (s *seats) leave(id domain.TaskID, v *viewer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rooms[id]
	r.viewers = slices.DeleteFunc(r.viewers, func(o *viewer) bool { return o == v })
	freed := r.holder == v
	if freed {
		r.holder = nil
	}
	if len(r.viewers) == 0 {
		delete(s.rooms, id)
		return freed
	}
	r.tell()
	return freed
}

// steering is whether v holds the seat.
func (s *seats) steering(id domain.TaskID, v *viewer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rooms[id]
	return r != nil && r.holder == v
}

// holder is the person who holds the seat and the name they show by, empty when nobody does.
func (s *seats) holder(id domain.TaskID) (domain.Person, string) {
	if s == nil {
		return "", ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.rooms[id]; r != nil && r.holder != nil {
		return r.holder.person, r.holder.name
	}
	return "", ""
}

// tell sends every connection the seat as it now stands, replacing a notice it has not read yet.
func (r *room) tell() {
	n := seatNotice{Watchers: []string{}}
	if r.holder != nil {
		n.Holder = r.holder.name
	}
	for _, v := range r.viewers {
		if v != r.holder && !slices.Contains(n.Watchers, v.name) {
			n.Watchers = append(n.Watchers, v.name)
		}
	}
	for _, v := range r.viewers {
		n.Seat = seatWatch
		if v == r.holder {
			n.Seat = seatSteer
		}
		select {
		case <-v.notices:
		default:
		}
		v.notices <- n
	}
}
