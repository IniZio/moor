package domain

import (
	"cmp"
	"slices"
	"time"
)

// Sleeper is a task whose Boxes sleep, and when they fell asleep: the zero time when not known, the longest asleep.
type Sleeper struct {
	Task  TaskID
	Since time.Time
}

type HostFree struct {
	Swap   *uint64
	Memory uint64
}

type HostFloors struct{ Swap, Memory uint64 }

func (f HostFloors) Under(free HostFree) bool {
	return free.Memory < f.Memory || free.Swap != nil && *free.Swap < f.Swap
}

// EvictLongestAsleep names the task whose sleeping Boxes the host stops, and false for none. A host under either floor
// frees room from the task that has slept longest, one at a time, so the next read of the host decides the next.
func EvictLongestAsleep(free HostFree, floors HostFloors, asleep []Sleeper) (TaskID, bool) {
	if !floors.Under(free) || len(asleep) == 0 {
		return "", false
	}
	longest := slices.MinFunc(asleep, func(a, b Sleeper) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Task, b.Task))
	})
	return longest.Task, true
}
