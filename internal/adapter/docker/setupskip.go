package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// labelWarmSetup holds a state's domain.SetupRecord as JSON, empty when the state has none.
const labelWarmSetup = "moor.warm.setup"

// maxRecord fits one docker commit argument; a larger record is left out, so that state always runs setup.
const maxRecord = 64 << 10

// recordScript prints the commit's tree listing, a NUL, then the setup line the Box last started, and nothing when none started.
const recordScript = `set -eu
cd "/workspace/${1:-}"
[ -f /tmp/moor-setup.pid.line ] || exit 0
` + treeListing + `
printf '\0'
cat /tmp/moor-setup.pid.line`

// setupRecord is the record of the Box's setup in the work tree at /workspace/<dir>, with the digest of its settings.
func (d *Docker) setupRecord(ctx context.Context, box, dir string) (string, error) {
	got, err := d.inspect(ctx, "container", []string{box})
	if err != nil || len(got) == 0 {
		return "", fmt.Errorf("read the Box's settings: %w", err)
	}
	out, err := boxOutput(ctx, box, recordScript, dir)
	if err != nil {
		return "", fmt.Errorf("read how setup ran: %w", err)
	}
	i := strings.LastIndexByte(out, 0)
	if i < 0 {
		return "", nil
	}
	return encodeRecord(domain.SetupRecord{Line: out[i+1:], Files: setupFiles(out[:i]), Settings: boxSettings(got[0].Config.Env, dir)})
}

// encodeRecord is the JSON of the record, empty when it is over maxRecord.
func encodeRecord(rec domain.SetupRecord) (string, error) {
	b, err := json.Marshal(rec)
	if err != nil || len(b) > maxRecord {
		return "", err //nolint:wrapcheck // a record of strings always encodes
	}
	return string(b), nil
}

// boxSettings is the digest of what a setup line runs with besides its text and the tree that a prepared state's key does
// not hash: the work tree's folder and the variables the Box settings set, named in BOX_ENV, with their values.
func boxSettings(env []string, dir string) string {
	vals := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vals[k] = v
	}
	names := strings.Fields(vals["BOX_ENV"])
	slices.Sort(names)
	set := [][2]string{}
	for _, n := range slices.Compact(names) {
		set = append(set, [2]string{n, vals[n]})
	}
	b, _ := json.Marshal(struct { //nolint:errchkjson // strings always encode
		Dir string
		Env [][2]string
	}{dir, set})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SetupState is what a work tree tells of its setup before it runs, as runner.SetupInputs says.
type SetupState struct {
	Started, Skipped bool
	Warm             string
	Built            *domain.SetupRecord
	Files            []domain.DepFile
	Settings         string
}

const setupStateScript = `set -eu
cd "/workspace/${1:-}"
if [ -e .git/moor-setup-skipped ]; then echo skipped
elif [ -e .git/moor-setup ] || [ -e .git/moor-setup.lock ]; then echo started
else echo fresh
` + treeListing + `
fi`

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
	word, listing, _ := strings.Cut(out, "\n")
	s.Skipped, s.Started, s.Files = word == "skipped", word == "started", setupFiles(listing)
	s.Settings = boxSettings(got[0].Config.Env, dir)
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
