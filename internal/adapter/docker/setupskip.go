package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// labelWarmSetup holds a state's domain.SetupRecord as JSON, empty when the state has none.
const labelWarmSetup = "moor.warm.setup"

// maxRecord fits one docker commit argument; a larger record is left out, so that state always runs setup.
const maxRecord = 64 << 10

// recordScript prints the commit's tree, a NUL, then the setup line the Box last started, and nothing when none started.
const recordScript = `set -eu
cd "/workspace/${1:-}"
[ -f /tmp/moor-setup.pid.line ] || exit 0
git ls-tree -r -z --full-tree HEAD
printf '\0'
cat /tmp/moor-setup.pid.line`

func setupRecord(ctx context.Context, box, dir string) (string, error) {
	out, err := boxOutput(ctx, box, recordScript, dir)
	if err != nil {
		return "", fmt.Errorf("read how setup ran: %w", err)
	}
	i := strings.LastIndexByte(out, 0)
	if i < 0 {
		return "", nil
	}
	return encodeRecord(out[i+1:], out[:i])
}

// encodeRecord is the JSON of the setup line and the setup inputs of a NUL-separated git ls-tree, empty when it is over maxRecord.
func encodeRecord(line, tree string) (string, error) {
	b, err := json.Marshal(domain.SetupRecord{Line: line, Files: setupFiles(tree)})
	if err != nil || len(b) > maxRecord {
		return "", err //nolint:wrapcheck // a record of strings always encodes
	}
	return string(b), nil
}

// setupFiles are the setup inputs and submodules of a NUL-separated git ls-tree, with their object ids.
func setupFiles(tree string) []domain.DepFile {
	var out []domain.DepFile
	for _, e := range strings.Split(tree, "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 && (f[1] == "commit" || domain.SetupInput(p)) {
			out = append(out, domain.DepFile{Path: p, Blob: f[2]})
		}
	}
	return out
}

// SetupState is what a work tree tells of its setup before it runs, as runner.SetupInputs says.
type SetupState struct {
	Started, Skipped bool
	Warm             string
	Built            *domain.SetupRecord
	Files            []domain.DepFile
}

const setupStateScript = `set -eu
cd "/workspace/${1:-}"
if [ -e .git/moor-setup-skipped ]; then echo skipped
elif [ -e .git/moor-setup ] || [ -e .git/moor-setup.lock ]; then echo started
else echo fresh; git ls-tree -r -z --full-tree HEAD; fi`

// SetupState reads the prepared state the task's Box n was made from and how its work tree at /workspace/<dir> stands.
func (d *Docker) SetupState(ctx context.Context, t domain.TaskID, n domain.BoxName, dir string) (SetupState, error) {
	var s SetupState
	if err := checkTask(t); err != nil {
		return s, err
	}
	box := d.name(t, n.Part())
	got, err := d.inspect(ctx, "container", []string{box})
	if err != nil || len(got) == 0 {
		return s, fmt.Errorf("docker: read the Box %s: %w", box, err)
	}
	l := got[0].Config.Labels
	s.Warm = l[labelWarm]
	if rec := l[labelWarmSetup]; rec != "" {
		s.Built = &domain.SetupRecord{}
		if err := json.Unmarshal([]byte(rec), s.Built); err != nil {
			return s, fmt.Errorf("docker: read the prepared state's record: %w", err)
		}
	}
	out, err := boxOutput(ctx, box, setupStateScript, dir)
	if err != nil {
		return s, fmt.Errorf("docker: read the work tree: %w", err)
	}
	word, tree, _ := strings.Cut(out, "\n")
	s.Skipped, s.Started, s.Files = word == "skipped", word == "started", setupFiles(tree)
	return s, nil
}

const skipScript = `set -eu
cd "/workspace/${2:-}"
printf '%s\n' "$1" >.git/moor-setup-skipped
cp .git/moor-setup-skipped .git/moor-setup`

func skipSetup(ctx context.Context, w workTree, why string) error {
	if _, err := boxScript(ctx, w.box, skipScript, why, w.dir); err != nil {
		return fmt.Errorf("mark the work tree set up: %w", err)
	}
	return nil
}
