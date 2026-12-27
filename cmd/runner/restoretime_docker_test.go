package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// bigSessionBytes is a session as large as moor saves, at 30 of the 32 MiB it caps one at.
const bigSessionBytes = 30 << 20

const bigSessionPath = "sessions/" + restoredID + ".log"

// reachedPrompt starts the reopened task s on a real desk and gives the seconds from the start's send to the note that
// the agent was typed its prompt, and the seconds the start's call took.
func reachedPrompt(t *testing.T, s wire.TaskStart) (promptAt, startedIn time.Duration, prefix, split string) {
	t.Helper()
	h, prefix := realHost(t)
	g := rigWithin(t, 5*time.Minute)
	g.promptWait = 200 * time.Millisecond
	var runnerLog lockedBuffer
	g.log = slog.New(slog.NewTextHandler(&runnerLog, nil))
	ls, stop := g.start(h, h.connect)
	defer stop()
	lines := watch(t, g.ctx, ls)
	s.Harness, s.Proxies, s.TypePrompt = h.start.Harness, h.start.Proxies, true
	began := time.Now()
	if err := call(g.ctx, ls, wire.KindTaskStart, s, nil); err != nil {
		t.Fatal(err)
	}
	startedIn = time.Since(began)
	await(t, g.ctx, lines, "the prompt noted", func(l wire.TaskWatchLine) bool {
		phase, _ := domain.NotePhase(l.Text)
		return l.Task == "t1" && l.Part == wire.NotePart && phase == domain.PhasePrompt
	})
	return time.Since(began), startedIn, prefix, splitOf(runnerLog.String())
}

var putBackLog = regexp.MustCompile(`the saved session was put back.* fetched=(\S+) placed=(\S+)`)

// splitOf is the download and the placing of the files, as the runner's log line gives them, or none.
func splitOf(log string) string {
	if m := putBackLog.FindStringSubmatch(log); m != nil {
		return "download " + m[1] + ", placing " + m[2]
	}
	return "no session put back"
}

// A reopened task whose saved session is 30 MiB reaches its agent's prompt in seconds, with the file in the new desk
// byte for byte, and the same task with no saved session is timed beside it, the two taking turns so a busy host
// weighs on both alike. Each line the test logs reads
// "<session|none> run N: to prompt X, start call Y", and the runner's own log line splits the download from the placing.
func TestAReopenedStartWithA30MiBSessionReachesItsPromptWithinTheFetchLimitAndPutsTheFileBackByteForByte(t *testing.T) {
	body := make([]byte, bigSessionBytes)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range body {
		body[i] = byte(rng.UintN(256))
	}
	for run := 1; run <= 5; run++ {
		for _, kind := range []string{"none", "session"} {
			t.Run(fmt.Sprintf("%s run %d", kind, run), func(t *testing.T) { timedStart(t, kind == "session", run, body) })
		}
	}
}

// timedStart reopens a task, with the saved session of body when withSession, and logs the seconds to its prompt.
func timedStart(t *testing.T, withSession bool, run int, body []byte) {
	t.Helper()
	s := reopenedStart("standin", nil)
	s.Held = nil
	if withSession {
		s.Session = savedSession(t, map[string]string{bigSessionPath: string(body)})
	}
	promptAt, startedIn, prefix, split := reachedPrompt(t, s)
	t.Logf("run %d, session %v: to prompt %.2fs, start call %.2fs, %s", run, withSession, promptAt.Seconds(), startedIn.Seconds(), split)
	if promptAt > time.Minute+30*time.Second {
		t.Errorf("the prompt took %v, want it within the fetch limit and the start", promptAt)
	}
	if !withSession {
		return
	}
	out, err := exec.Command("docker", "exec", "-u", "2000000000", prefix+"-t1-desk", "sh", "-c", "sha256sum < /desk/resumed.session").Output()
	if err != nil {
		t.Fatalf("hash the session file the agent found at launch: %v", err)
	}
	want, got := sha256.Sum256(body), strings.Fields(string(out))[0]
	if got != hex.EncodeToString(want[:]) {
		t.Errorf("the new desk held sha256 %s at launch, want the saved %x", got, want)
	}
	t.Logf("run %d: the file in the new desk, sha256 %s, is the saved one", run, got)
}
