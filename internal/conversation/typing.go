package conversation

import (
	"bytes"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// typingPause is how long after a key a person counts as still in the middle of their line. A terminal left open with
// nothing typed holds nothing back.
const typingPause = 30 * time.Second

// typing is when a person last typed in each task's terminal on this replica, without yet sending their line.
type typing struct {
	mu sync.Mutex
	at map[domain.TaskID]time.Time
}

// Typing tells whether a person is in the middle of a line in the terminal of task id, which a line typed now would join.
func (k *Keyboard) Typing(id domain.TaskID) bool {
	if k == nil {
		return false
	}
	k.typing.mu.Lock()
	defer k.typing.mu.Unlock()
	at, ok := k.typing.at[id]
	return ok && time.Since(at) < typingPause
}

// Keys hears what a person typed: Enter sends the line, so nobody is in the middle of one after it.
func (k *Keyboard) Keys(id domain.TaskID, b []byte) {
	switch {
	case k == nil:
	case bytes.HasSuffix(b, []byte("\r")):
		k.typing.done(id)
	default:
		k.typing.now(id)
	}
}

func (y *typing) now(id domain.TaskID) {
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.at == nil {
		y.at = map[domain.TaskID]time.Time{}
	}
	y.at[id] = time.Now()
}

func (y *typing) done(id domain.TaskID) {
	y.mu.Lock()
	defer y.mu.Unlock()
	delete(y.at, id)
}
