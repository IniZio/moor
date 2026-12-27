package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// plantedClaude is a ~/.claude holding the session /share/claude/session names beside what no save may take: the
// credentials, links out of the folder and onto the credentials, 65 other files and one over the cap.
const plantedClaude = `set -e
mkdir -p /share/claude /tmp/outside && echo s1 > /share/claude/session && echo leaked > /tmp/outside/s1.jsonl
c=~/.claude && mkdir -p $c/projects/-workspace $c/projects/-out $c/projects/-cred
printf '{"turn":1}\n' > $c/projects/-workspace/s1.jsonl
echo secret > $c/.credentials.json
ln -s /tmp/outside/s1.jsonl $c/projects/-out/s1.jsonl
ln -s /tmp/outside $c/projects/-dirout
ln -s ../../.credentials.json $c/projects/-cred/s1.jsonl
for i in $(seq 1 65); do echo $i > $c/projects/-workspace/other$i.jsonl; done
truncate -s $(((32 << 20) + 1)) $c/projects/-workspace/big.jsonl && chmod 000 $c/projects/-workspace/big.jsonl`

// claudeDeclared reads claude's session declaration from the desk image, with the id its id file holds put in.
func claudeDeclared(t *testing.T, d *Docker, task domain.TaskID) (folder, files string) {
	t.Helper()
	ctx := context.Background()
	read := func(dir, name string) string {
		r, err := d.OpenDesk(ctx, task, dir, name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if cerr := r.Close(); err != nil || cerr != nil {
			t.Fatalf("read %s/%s: %v, %v", dir, name, err, cerr)
		}
		return string(b)
	}
	var idFile string
	for line := range strings.Lines(read("/usr/local/lib/harness", "claude.session")) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), ": ")
		switch k {
		case "folder":
			folder = v
		case "files":
			files = v
		case "id-file":
			idFile = v
		}
	}
	id := strings.TrimSpace(read(path.Dir(idFile), path.Base(idFile)))
	return folder, strings.ReplaceAll(files, "{id}", id)
}

func TestClaudesDeclaredSessionListsItsSessionFileAloneFromAPlantedFolder(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, plantedClaude)
	folder, files := claudeDeclared(t, d, task)
	got, err := d.DeskFiles(context.Background(), task, folder, files)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("{\"turn\":1}\n"))
	want := []SharedFile{{Path: "projects/-workspace/s1.jsonl", Size: 11, SHA256: hex.EncodeToString(sum[:])}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s %s listed %+v, want the session file alone, %+v", folder, files, got, want)
	}
}

func TestADeskListOverTheSessionCapsIsRefusedBeforeAFileIsHashed(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, plantedClaude)
	_, err := d.DeskFiles(context.Background(), task, "~/.claude", "projects/-workspace/*.jsonl")
	refusedWith(t, err, "more than 64 files that match")
	onDesk(t, d, task, "rm ~/.claude/projects/-workspace/other*.jsonl")
	_, err = d.DeskFiles(context.Background(), task, "~/.claude", "projects/-workspace/*.jsonl")
	refusedWith(t, err, "33554444 bytes, over the 33554432")
}
