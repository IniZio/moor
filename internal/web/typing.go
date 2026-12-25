package web

import (
	"bytes"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// typingPause is how long after a key a person counts as still in the middle of their line. A terminal left open with
// nothing typed holds nothing back.
const typingPause = 30 * time.Second

// Typing is when a person last typed in each task's terminal on this replica, without yet sending their line. The nil
// one knows of nobody.
type Typing struct {
	mu sync.Mutex
	at map[domain.TaskID]time.Time
}

// Now tells whether a person is in the middle of a line in the terminal of task id, which a line typed now would join.
func (y *Typing) Now(id domain.TaskID) bool {
	if y == nil {
		return false
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	at, ok := y.at[id]
	return ok && time.Since(at) < typingPause
}

// keys hears what a person typed: Enter sends the line, so nobody is in the middle of one after it.
func (y *Typing) keys(id domain.TaskID, b []byte) {
	if bytes.HasSuffix(b, []byte("\r")) {
		y.done(id)
		return
	}
	if y == nil {
		return
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.at == nil {
		y.at = map[domain.TaskID]time.Time{}
	}
	y.at[id] = time.Now()
}

func (y *Typing) done(id domain.TaskID) {
	if y == nil {
		return
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	delete(y.at, id)
}
