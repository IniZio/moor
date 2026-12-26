package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func sumHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// plantedLinks is a ~/.claude whose projects folder links out of it and whose one session file links onto a file outside.
const plantedLinks = `set -e
mkdir -p /tmp/outside ~/.claude/projects/-workspace && echo untouched > /tmp/outside/s1.jsonl
ln -s /tmp/outside ~/.claude/projects/-dirout
ln -s /tmp/outside/s1.jsonl ~/.claude/projects/-workspace/linked.jsonl`

// A restore writes the saved bytes, a NUL and every byte value among them, below the declared folder, the folders between
// made, and writes nothing through a link or outside the folder.
func TestADeskPutWritesTheBytesBelowTheFolderAndNothingThroughALinkOrOutsideIt(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, plantedLinks)
	ctx := context.Background()
	body := make([]byte, 256)
	for i := range body {
		body[i] = byte(i)
	}
	if err := d.PutDesk(ctx, task, "~/.claude", "projects/-new/s1.jsonl", body); err != nil {
		t.Fatal(err)
	}
	if got := onDesk(t, d, task, "sha256sum < ~/.claude/projects/-new/s1.jsonl | cut -c1-64"); strings.TrimSpace(got) != sumHex(body) {
		t.Fatalf("the desk holds bytes of sha256 %s, want %s", got, sumHex(body))
	}
	for _, p := range []string{"projects/-dirout/s1.jsonl", "projects/-workspace/linked.jsonl", "../outside.jsonl", "projects/../../x", "/tmp/outside/s1.jsonl"} {
		if err := d.PutDesk(ctx, task, "~/.claude", p, []byte("planted")); err == nil {
			t.Errorf("a put at %s was not refused", p)
		}
	}
	if got := onDesk(t, d, task, "cat /tmp/outside/s1.jsonl; ls -A /tmp/outside ~ | tr '\\n' ' '"); strings.Contains(got, "planted") || !strings.HasPrefix(got, "untouched") || strings.Contains(got, "outside.jsonl") {
		t.Fatalf("outside the folder the desk holds %q", got)
	}
}
