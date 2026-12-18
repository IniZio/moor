package transcript

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// run is what the desk's shell prints for the follower's next read, with home as the desk user's home.
func run(t *testing.T, f *Follower, home string) []Item {
	t.Helper()
	cmd := exec.Command("sh", f.Args()...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	items, err := f.Read(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestTheFollowerReadsEachLineOnceAndWaitsForAHalfWrittenOne(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude/projects/-work repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "s1.jsonl")
	line := func(id, text string) string {
		return `{"type":"assistant","uuid":"` + id + `","message":{"id":"m","content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
	}
	write := func(s string) { appendTo(t, file, s) }
	f, ok := Follow("claude")
	if !ok {
		t.Fatal("claude has no follower")
	}
	ids(t, run(t, f, home))
	half := line("a2", "second")
	write(line("a1", "first") + half[:20])
	if got := ids(t, run(t, f, home)); got != "a1" {
		t.Fatalf("first read %q", got)
	}
	if got := ids(t, run(t, f, home)); got != "" {
		t.Fatalf("a read with nothing new gave %q", got)
	}
	write(half[20:] + line("a3", "third"))
	if got := ids(t, run(t, f, home)); got != "a2 a3" {
		t.Fatalf("second read %q", got)
	}
	if !strings.Contains(strings.Join(f.Args(), " "), file+"=") {
		t.Fatalf("args %v keep no offset of %s", f.Args(), file)
	}
}

func TestAHarnessWithNoParserHasNoFollower(t *testing.T) {
	if _, ok := Follow("grok"); ok {
		t.Error("grok has a follower")
	}
}

func appendTo(t *testing.T, file, s string) {
	t.Helper()
	fh, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	if _, err := fh.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// ids are the source ids of the messages in items, in order.
func ids(t *testing.T, items []Item) string {
	t.Helper()
	var out []string
	for _, it := range items {
		out = append(out, it.Data.(domain.MessageData).ID)
	}
	return strings.Join(out, " ")
}
