package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// WarmState is a repository's warm state on one machine: the image committed from a clean Box after setup ran on the
// default branch at Commit, and the golden volume of that Box's inner Docker data. Key names the inputs it was built from.
type WarmState struct {
	Key     string
	Image   string
	Volume  string
	BuiltAt time.Time
	Commit  string
	// Output is the tail of the setup line's output, and ImageBytes the image's size as Docker lists it. A build the
	// runner made fills both, and a state read back from a row or a label leaves them empty.
	Output     string
	ImageBytes int64
}

// WarmPhase is where one warm build of a repository on a machine stands. The portal queues builds, and a machine's
// link holder takes the oldest when the machine builds nothing.
type WarmPhase string

const (
	WarmQueued   WarmPhase = "queued"
	WarmBuilding WarmPhase = "building"
	WarmReady    WarmPhase = "ready"
	WarmFailed   WarmPhase = "failed"
)

// WarmRow is one row of warm_states: the build of Key for Repo on Machine. Branch and Commit are the default branch
// head the key was read at, and once ready Commit is the one built. HomeCommit is the home the setup line and patches
// were read at. UsedAt is the last task start of the repository on the machine, shared by all its rows. Output is the
// tail of the build's setup output, for a ready build and a failed one. StartedAt and EndedAt bound the build, and
// ImageBytes is the image's size once ready.
type WarmRow struct {
	Repo       Repo
	Machine    RunnerID
	Key        string
	Phase      WarmPhase
	Branch     string
	Commit     Commit
	HomeCommit Commit
	Image      string
	Volume     string
	Failure    string
	// Box is the content of the Box image the key was read with, empty on a row from before rows named it.
	Box string
	// Dir is the Dir of the inputs the key was read with, empty on a row from before rows named it: built at Workspace.
	Dir        string
	QueuedAt   time.Time
	BuiltAt    time.Time
	UsedAt     time.Time
	Output     string
	ImageBytes int64
	StartedAt  time.Time
	EndedAt    time.Time
	// Task is the Prepare task that makes the state, empty for one a build makes.
	Task TaskID
}

// Ended is when the build ended, from the rows that predate the end time the time it was built, else queued.
func (w WarmRow) Ended() time.Time {
	switch {
	case !w.EndedAt.IsZero():
		return w.EndedAt
	case !w.BuiltAt.IsZero():
		return w.BuiltAt
	}
	return w.QueuedAt
}

// State is the warm state a ready row names.
func (w WarmRow) State() WarmState {
	return WarmState{Key: w.Key, Image: w.Image, Volume: w.Volume, BuiltAt: w.BuiltAt, Commit: string(w.Commit)}
}

// rebuildMark joins a key and the time a person asked for its rebuild.
const rebuildMark = "#"

// RebuildKey is the key of a rebuild a person asked for at the time. It is a row of its own beside the ready one of
// the same inputs, so a rebuild that fails leaves the ready state, and one that is ready is the newer, which tasks pick
// and the older one's removal follows.
func RebuildKey(key string, at time.Time) string {
	return BaseKey(key) + rebuildMark + strconv.FormatInt(at.Unix(), 10)
}

func BaseKey(key string) string {
	base, _, _ := strings.Cut(key, rebuildMark)
	return base
}

// warmBuildPrefix starts the name of every warm build, which no task id has, so the proxy routes can tell them apart.
const warmBuildPrefix = "warm-"

// Build is the name the build's Box and its egress proxy go by, the same for every send of the one build.
func (w WarmRow) Build() TaskID {
	sum := sha256.Sum256([]byte(string(w.Machine) + "\x00" + w.Repo.String() + "\x00" + w.Key))
	return TaskID(warmBuildPrefix + hex.EncodeToString(sum[:8]))
}

// IsWarmBuild says whether id names a warm build rather than a task.
func IsWarmBuild(id TaskID) bool { return strings.HasPrefix(string(id), warmBuildPrefix) }

// WarmBuild is a build a machine runs now: its row, and the setup line and patches of the home it was keyed at.
type WarmBuild struct {
	Row     WarmRow
	Setup   string
	Patches []Patch
}

// WarmPlace is a repository on a machine.
type WarmPlace struct {
	Repo    Repo
	Machine RunnerID
}

// DepFile is a dependency file at the default branch head and its git blob id.
type DepFile struct{ Path, Blob string }

// Patch is a patch file of the team's home, applied before the setup line.
type Patch struct{ Name, Diff string }

// WarmHead is a repository's default branch as the forge reads it with no checkout: the branch, its head commit, and
// the dependency files there.
type WarmHead struct {
	Branch string
	Commit Commit
	Files  []DepFile
}

// WarmInputs is what a warm state is built from, and so what its key hashes.
type WarmInputs struct {
	Repo Repo
	// Dir is the work tree's directory below Workspace the build sets up in, empty for Workspace itself.
	Dir     string
	Files   []DepFile
	Patches []Patch
	Setup   string
	Box     string
}

// Key hashes the inputs. The order the files and patches come in does not change it.
func (in WarmInputs) Key() string {
	var b strings.Builder
	b.WriteString("moor warm 1\nrepo " + strings.ToLower(in.Repo.String()) + "\nbox " + in.Box + "\nsetup " + in.Setup + "\n")
	if in.Dir != "" {
		b.WriteString("moor warm 2\ndir " + in.Dir + "\n")
	}
	files := slices.SortedFunc(slices.Values(in.Files), func(a, b DepFile) int { return strings.Compare(a.Path, b.Path) })
	for _, f := range files {
		b.WriteString("file " + f.Path + " " + f.Blob + "\n")
	}
	patches := slices.SortedFunc(slices.Values(in.Patches), func(a, b Patch) int { return strings.Compare(a.Name, b.Name) })
	for _, p := range patches {
		sum := sha256.Sum256([]byte(p.Diff))
		b.WriteString("patch " + p.Name + " " + hex.EncodeToString(sum[:]) + "\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// DependencyFile says whether a file of the repository, by its path from the root, is one the warm key reads: a
// lockfile, a Dockerfile or compose file at any depth, or the Makefile at the root.
func DependencyFile(p string) bool {
	base := path.Base(p)
	switch {
	case p == "Makefile", base == "go.sum", base == "Package.resolved", base == "npm-shrinkwrap.json":
		return true
	case base == "Dockerfile", strings.HasPrefix(base, "Dockerfile."), strings.HasSuffix(strings.ToLower(base), ".dockerfile"):
		return true
	case composeFile(base):
		return true
	}
	for _, suffix := range []string{".lock", ".lockb", ".lockfile", "-lock.json", "-lock.yaml", ".lock.json"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func composeFile(base string) bool {
	if !strings.HasSuffix(base, ".yml") && !strings.HasSuffix(base, ".yaml") {
		return false
	}
	return strings.HasPrefix(base, "compose.") || strings.HasPrefix(base, "docker-compose.")
}

// WarmPick is what a task start found for its repository on its machine: the state it starts from, nil for cold
// with Cold saying why, and Failed, a build newer than the state used that failed.
type WarmPick struct {
	Use    *WarmRow
	Failed *WarmRow
	Cold   string
}

// The reasons a task starts cold.
const (
	ColdNone     = "no warm state for this repository on this host yet"
	ColdBuilding = "the first warm state for this repository on this host is still building"
	ColdFailed   = "the warm build for this repository on this host failed"
	ColdOld      = "this host's runner is too old to start from a warm state"
	ColdNoSetup  = "this repository's settings have no setup command"
	ColdOldBox   = "the warm state was built with an older Box image; rebuilding"
	ColdPrepares = "this task prepares the repository for later tasks"
	ColdNoRepo   = "this task has no repository of its own"
	ColdMissing  = "the warm state was missing on this host; the Box starts without it"
)

// ErrWarmMissing says the host has no image or no golden volume of the warm state a Box was to start from.
var ErrWarmMissing = errors.New("the warm state is not on this host")

// PickWarm chooses from the repository's rows on the machine the newest ready one built with box, the content of the
// machine's Box image now. An empty box, or a row that does not name its own, matches any. warmOK is false for a runner
// that cannot start from a warm state.
func PickWarm(rows []WarmRow, warmOK bool, box string) WarmPick {
	if !warmOK {
		return WarmPick{Cold: ColdOld}
	}
	usable := slices.DeleteFunc(slices.Clone(rows), func(r WarmRow) bool { return r.Phase == WarmReady && !r.builtWith(box) })
	p := WarmPick{Use: newest(usable, WarmReady, func(r *WarmRow) time.Time { return r.BuiltAt })}
	p.Failed = newest(rows, WarmFailed, func(r *WarmRow) time.Time { return r.QueuedAt })
	if p.Failed != nil && p.Use != nil && p.Failed.QueuedAt.Before(p.Use.QueuedAt) {
		p.Failed = nil
	}
	if p.Use != nil {
		return p
	}
	p.Cold = ColdNone
	switch {
	case len(usable) < len(rows):
		p.Cold = ColdOldBox
	case p.Failed != nil:
		p.Cold = ColdFailed
	case len(rows) > 0:
		p.Cold = ColdBuilding
	}
	return p
}

func (w WarmRow) builtWith(box string) bool { return box == "" || w.Box == "" || w.Box == box }

// newest is the row in phase with the latest time, nil for none.
func newest(rows []WarmRow, phase WarmPhase, when func(*WarmRow) time.Time) *WarmRow {
	var out *WarmRow
	for i := range rows {
		if r := &rows[i]; r.Phase == phase && (out == nil || when(r).After(when(out))) {
			out = r
		}
	}
	return out
}

// Line is the one line the Run page shows under Set up, such as
// "Warm state 3f9a2c from main at 8d1e04f, built 2 days ago". A failure too long for it is cut at a word, and its full
// reason follows on a second line.
func (p WarmPick) Line(now time.Time) string {
	var line string
	if u := p.Use; u != nil {
		line = fmt.Sprintf("Warm state %s from %s at %s, built %s", shortKey(u.Key), u.Branch, u.Commit.Short(), ago(now.Sub(u.BuiltAt)))
	} else {
		line = "Cold: " + p.Cold
	}
	if f := p.Failed; f != nil {
		reason := strings.Join(strings.Fields(f.Failure), " ")
		short := cutAtWord(reason, maxReason)
		line += fmt.Sprintf(". A newer build, %s, failed: %s", shortKey(f.Key), short)
		if short != reason {
			line += "\n" + reason
		}
	}
	return line
}

func shortKey(k string) string {
	if len(k) > 6 {
		return k[:6]
	}
	return k
}

const maxReason = 300

// cutAtWord keeps s whole when it has at most n runes, else cuts it before the word that crosses n, so no path or URL
// is cut in two, and ends it with an ellipsis. A single word longer than n is cut at n.
func cutAtWord(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ;,:") + "…"
}

func ago(d time.Duration) string {
	unit := func(n int, one string) string {
		if n == 1 {
			return "1 " + one + " ago"
		}
		return fmt.Sprintf("%d %ss ago", n, one)
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return unit(int(d/time.Minute), "minute")
	case d < 48*time.Hour:
		return unit(int(d/time.Hour), "hour")
	}
	return unit(int(d/(24*time.Hour)), "day")
}

const (
	maxOutputLines = 200
	maxOutputBytes = 32 << 10
)

// OutputTail keeps the last lines of a build's output, at most 200 lines and 32 KiB, and cuts at a line start.
func OutputTail(s string) string {
	s = strings.TrimRight(s, "\n")
	lines := strings.Split(s, "\n")
	s = strings.Join(lines[max(0, len(lines)-maxOutputLines):], "\n")
	if len(s) > maxOutputBytes {
		s = s[len(s)-maxOutputBytes:]
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return s
}

// WarmKeepUnused is how long a warm state stays on a machine unused: after its repository's last task there and after its
// own save. It is also the age past which a machine removes warm objects that have no row.
const WarmKeepUnused = 24 * time.Hour
