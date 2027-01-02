package machine

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheNotesOfAHeldBoxReachItsRowWithTheirTimes(t *testing.T) {
	k := newKeepRig(t)
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	at := k.clock.Now().Add(-time.Hour)
	want := map[string]domain.BoxNote{}
	for i, phase := range domain.BoxNotes {
		n := domain.BoxNote{Detail: "detail of " + phase, At: at.Add(time.Duration(i) * time.Minute)}
		k.h.line(context.Background(), wire.TaskWatchLine{Fence: wire.Fence{Task: string(b.Key)}, Part: wire.NotePart, Text: domain.NoteText(phase, n.Detail), At: n.At})
		want[phase] = n
	}
	if got, err := k.mem.BoxByKey(context.Background(), b.Key); err != nil || !reflect.DeepEqual(got.Notes, want) {
		t.Fatalf("the Box has notes %v, %v, want %v", got.Notes, err, want)
	}
	k.h.line(context.Background(), wire.TaskWatchLine{Fence: wire.Fence{Task: string(b.Key)}, Part: wire.NotePart, Text: domain.NoteText(domain.PhaseDisk, domain.DiskGrew(1<<30))})
	if got, _ := k.mem.BoxByKey(context.Background(), b.Key); !got.Notes[domain.PhaseDisk].At.Equal(k.clock.Now()) {
		t.Errorf("a note of an older runner, with no time, is kept as %v, want told now", got.Notes[domain.PhaseDisk])
	}
}
