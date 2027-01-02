package machine

import (
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// PlaceTaskOf is t as machine id weighs it in room, with ahead the run of its saved task it waits behind and def the
// default host, each empty when none.
// A task with no start record yet gets one that types its prompt when the portal types prompts.
func PlaceTaskOf(t domain.Task, ahead domain.TaskID, def, id domain.RunnerID, room domain.Room) domain.PlaceTask {
	p := domain.PlaceTask{ID: t.ID, Slots: t.Slots(), BehindRun: ahead}
	p.Host, _ = t.WantedHost(def)
	if t.Lock == nil && room.Typed {
		t.Lock = &domain.Lock{PromptTyped: true}
	}
	if n, ok := lacks(t, room.Proto); ok {
		p.Lacks = fmt.Sprintf("%s's runner speaks protocol %d; this task %s, which needs %d", id, room.Proto, n.what, n.proto)
	}
	return p
}

// need is what a task and its start record ask of the runner that starts it, and the first protocol that gives it.
type need struct {
	proto int
	what  string
	of    func(domain.Task) bool
}

var needs = []need{
	{wire.ProtoPrefetch, "keeps a work tree per repository", func(t domain.Task) bool { return t.Layout() == domain.LayoutPerRepo }},
	{wire.ProtoTypedPrompt, "has its prompt typed once its agent lists the moor tools", func(t domain.Task) bool { return t.Lock != nil && t.Lock.PromptTyped }},
	{wire.ProtoWarmSave, "saves its Box as its repository's warm state", func(t domain.Task) bool { return t.Prepare != nil }},
	{wire.ProtoHandover, "starts again from a written summary of its conversation", domain.Task.Reopened},
}

// lacks is the newest need of t that a runner of protocol proto is too old for.
func lacks(t domain.Task, proto int) (need, bool) {
	var out need
	for _, n := range needs {
		if n.of(t) && proto < n.proto {
			out = n
		}
	}
	return out, out.of != nil
}
