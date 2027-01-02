package runner

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestASecondMoveToldInTheSameWordsIsSentAgainWithItsOwnTime(t *testing.T) {
	r := New(Config{})
	lines, unsub := r.hub.sub()
	defer unsub()
	f := wire.Fence{Task: "box-1", Run: 1, Gen: 1}
	r.tell(f, domain.PhaseMoved, domain.MovedDetail(true, ""))
	time.Sleep(time.Millisecond)
	r.tell(f, domain.PhaseMoved, domain.MovedDetail(true, ""))
	if len(lines) != 2 {
		t.Fatalf("two moves sent %d lines, want 2", len(lines))
	}
	first, second := <-lines, <-lines
	if first.Text != "box moved: processes kept" || second.Text != first.Text || !second.At.After(first.At) {
		t.Errorf("sent %+v then %+v, want the move twice, the second later", first, second)
	}
	if kept := r.jobLevels(f); len(kept) != 1 || kept[0] != second {
		t.Errorf("a new watch gets %+v, want the second move alone", kept)
	}
}
