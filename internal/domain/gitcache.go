package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a mirror is called on disk and in Docker; every shard reads these, none spells them again.
const (
	GitCacheLabel     = "moor.git"
	GitCacheStateFile = "moor-mirror"
	GitCacheLockFile  = "moor.lock"
	GitCacheMountRoot = "/git-cache"
	mirrorVolumeInfix = "-git-"
	maxMirrorSegment  = 200
)

// MirrorKey is the lower-cased host/path a mirror's label carries and its volume name hashes.
func MirrorKey(r Repo) string {
	return strings.ToLower(string(r.Host)) + "/" + strings.ToLower(string(r.Path))
}

// RepoOfMirrorKey reads a label back into the repository. A host never holds a slash, so the first one splits it.
func RepoOfMirrorKey(key string) (Repo, bool) {
	host, path, ok := strings.Cut(key, "/")
	if !ok || host == "" || path == "" {
		return Repo{}, false
	}
	return Repo{Host: RepoHost(host), Path: RepoPath(path)}, true
}

// MirrorVolumePrefix starts the name of every mirror volume of a product whose files the uid owner owns, to list them by.
func MirrorVolumePrefix(prefix, owner string) string { return prefix + mirrorVolumeInfix + owner + "-" }

// MirrorVolume is the Docker volume that holds the repository's mirror, its files owned by the uid owner, so Boxes
// of another uid fill a mirror of their own. Callers pass a complete repository.
func MirrorVolume(prefix, owner string, r Repo) string {
	sum := sha256.Sum256([]byte(MirrorKey(r)))
	return MirrorVolumePrefix(prefix, owner) + hex.EncodeToString(sum[:8])
}

// MirrorMount is where a mirror is mounted. Each character outside [a-z0-9._-] is escaped as %XX, so two repositories
// never share a path, and no segment but the last ends in ".git", so one mirror never sits inside another.
func MirrorMount(r Repo) string {
	segs := append([]string{string(r.Host)}, strings.Split(string(r.Path), "/")...)
	for i, s := range segs {
		segs[i] = mirrorSegment(s, i == len(segs)-1)
	}
	return GitCacheMountRoot + "/" + strings.Join(segs, "/") + ".git"
}

func mirrorSegment(s string, last bool) string {
	s = strings.ToLower(s)
	if s == "" {
		return "%"
	}
	out := escapeMirrorBytes(s)
	if out == "." || out == ".." {
		out = strings.ReplaceAll(out, ".", "%2E")
	}
	if !last {
		if base, ok := strings.CutSuffix(out, ".git"); ok {
			out = base + "%2Egit"
		}
	}
	if len(out) > maxMirrorSegment {
		sum := sha256.Sum256([]byte(s))
		out = out[:maxMirrorSegment-17] + "~" + hex.EncodeToString(sum[:8])
	}
	return out
}

func escapeMirrorBytes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; strings.IndexByte("abcdefghijklmnopqrstuvwxyz0123456789-_.", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// GitCacheLimits are the values a caller passes in. A zero field turns its rule off. FillBound is the most a fill of
// a mirror with no finished fill may hold its lock; FillLimit gives a refresh's. FillStall is how long git's transfer
// may move less than one byte a second before git ends it.
type GitCacheLimits struct {
	UnusedFor     time.Duration
	Budget        int64
	FreeFloor     int64
	MaxPacks      int
	CheckoutBound int64
	FillBound     time.Duration
	FillStall     time.Duration
}

// refreshTimes is how many times its first fill a refresh may take: a refresh fetches only what is new.
const refreshTimes = 3

// DefaultGitCacheLimits are the owner's defaults. They are a starting value for configuration, never read by the rules.
func DefaultGitCacheLimits() GitCacheLimits {
	return GitCacheLimits{
		UnusedFor: 30 * 24 * time.Hour, Budget: 20 << 30, FreeFloor: 5 << 30, MaxPacks: 20, CheckoutBound: 10_000_000,
		FillBound: 30 * time.Minute, FillStall: time.Minute,
	}
}

// FillLimit is the most a fill may hold the mirror's lock, given the mirror's first fill in seconds, zero for none: a
// first fill gets FillBound, a refresh refreshTimes its first fill, at least two stall windows so git's own stall
// check ends a stalled transfer first, at most FillBound. Zero is no limit.
func (l GitCacheLimits) FillLimit(firstFillSeconds float64) time.Duration {
	if l.FillBound <= 0 || firstFillSeconds <= 0 {
		return l.FillBound
	}
	return min(l.FillBound, max(time.Duration(firstFillSeconds*refreshTimes*float64(time.Second)), 2*l.FillStall))
}

func (l GitCacheLimits) LowOnSpace(free int64) bool { return l.FreeFloor > 0 && free < l.FreeFloor }
func (l GitCacheLimits) TooManyPacks(n int) bool    { return l.MaxPacks > 0 && n > l.MaxPacks }

// MirrorState is the file a mirror's fill writes last, so a mirror without one is not trusted.
type MirrorState struct {
	Branch           string
	Tip              Commit
	FirstFillSeconds float64
	FilledAt         time.Time
	RefreshedAt      time.Time
}

const mirrorStateHeader = "moor-mirror 1"

var ErrBadMirrorState = errors.New("bad mirror state file")

func (s MirrorState) Encode() string {
	return fmt.Sprintf("%s\nbranch %s\ntip %s\nfirst-fill-seconds %s\nfilled-at %s\nrefreshed-at %s\n", mirrorStateHeader, s.Branch, s.Tip,
		strconv.FormatFloat(s.FirstFillSeconds, 'f', -1, 64), s.FilledAt.UTC().Format(time.RFC3339), s.RefreshedAt.UTC().Format(time.RFC3339))
}

func ParseMirrorState(text string) (MirrorState, error) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if lines[0] != mirrorStateHeader {
		return MirrorState{}, ErrBadMirrorState
	}
	var s MirrorState
	for _, l := range lines[1:] {
		k, v, _ := strings.Cut(l, " ")
		var err error
		switch k {
		case "branch":
			s.Branch = v
		case "tip":
			s.Tip = Commit(v)
		case "first-fill-seconds":
			s.FirstFillSeconds, err = strconv.ParseFloat(v, 64)
		case "filled-at":
			s.FilledAt, err = time.Parse(time.RFC3339, v)
		case "refreshed-at":
			s.RefreshedAt, err = time.Parse(time.RFC3339, v)
		}
		if err != nil {
			return MirrorState{}, fmt.Errorf("%w: %s: %w", ErrBadMirrorState, k, err)
		}
	}
	return s, nil
}

// MirrorRow is one repository's mirror on one machine, as the portal stores it.
type MirrorRow struct {
	Repo             Repo
	Machine          RunnerID
	Branch           string
	Tip              Commit
	SizeBytes        int64
	Packs            int
	FilledAt         time.Time
	RefreshedAt      time.Time
	UsedAt           time.Time
	FirstFillSeconds float64
	Failure          string
}

// LastUse is when a task last read the mirror, else when it was filled.
func (m MirrorRow) LastUse() time.Time {
	if m.UsedAt.IsZero() {
		return m.FilledAt
	}
	return m.UsedAt
}

// Line is the one line of the Repositories page for this machine: size, tip, last fetch, last use, or the failure.
func (m MirrorRow) Line(now time.Time) string {
	if m.Failure != "" {
		return "Failed: " + cutAtWord(strings.Join(strings.Fields(m.Failure), " "), maxReason)
	}
	fetched, used := m.RefreshedAt, "not used yet"
	if fetched.IsZero() {
		fetched = m.FilledAt
	}
	if !m.UsedAt.IsZero() {
		used = "last used " + ago(now.Sub(m.UsedAt))
	}
	return fmt.Sprintf("%s, %s at %s, fetched %s, %s", gcBytes(m.SizeBytes), m.Branch, m.Tip.Short(), ago(now.Sub(fetched)), used)
}

type MirrorRemovalReason string

const (
	RemoveLeftApp    MirrorRemovalReason = "repository left the app"
	RemoveUnused     MirrorRemovalReason = "unused"
	RemoveOverBudget MirrorRemovalReason = "over budget"
)

// MirrorRemoval is a mirror to remove and why, with Why in words for a log or a page.
type MirrorRemoval struct {
	Row    MirrorRow
	Reason MirrorRemovalReason
	Why    string
}

// MirrorRemovals decides which mirrors to remove, machine by machine: those of repositories not in allowed, those
// unused for the limit, then the least recently used until what is left fits the budget. A nil allowed means the
// list is unknown and no mirror is judged on it; an empty one means the app has no repository. Mirrors in use are the
// runner's to keep, which it reports as busy.
func MirrorRemovals(rows []MirrorRow, allowed []Repo, now time.Time, lim GitCacheLimits) []MirrorRemoval {
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b MirrorRow) int {
		return strings.Compare(string(a.Machine)+"\x00"+MirrorKey(a.Repo), string(b.Machine)+"\x00"+MirrorKey(b.Repo))
	})
	var in map[string]bool
	if allowed != nil {
		in = map[string]bool{}
		for _, r := range allowed {
			in[MirrorKey(r)] = true
		}
	}
	var out []MirrorRemoval
	for start := 0; start < len(rows); {
		end := start
		for end < len(rows) && rows[end].Machine == rows[start].Machine {
			end++
		}
		out = append(out, machineRemovals(rows[start:end], in, now, lim)...)
		start = end
	}
	return out
}

func machineRemovals(rows []MirrorRow, allowed map[string]bool, now time.Time, lim GitCacheLimits) []MirrorRemoval {
	var out []MirrorRemoval
	var kept []MirrorRow
	for _, r := range rows {
		age := now.Sub(r.LastUse())
		switch {
		case allowed != nil && !allowed[MirrorKey(r.Repo)]:
			out = append(out, MirrorRemoval{r, RemoveLeftApp, "the repository left the app"})
		case lim.UnusedFor > 0 && !r.LastUse().IsZero() && age >= lim.UnusedFor:
			out = append(out, MirrorRemoval{r, RemoveUnused, fmt.Sprintf("unused for %d days, the limit is %d", int(age/(24*time.Hour)), int(lim.UnusedFor/(24*time.Hour)))})
		default:
			kept = append(kept, r)
		}
	}
	if lim.Budget <= 0 {
		return out
	}
	var total int64
	for _, r := range kept {
		total += r.SizeBytes
	}
	slices.SortStableFunc(kept, func(a, b MirrorRow) int { return a.LastUse().Compare(b.LastUse()) })
	held := total
	for _, r := range kept {
		if held <= lim.Budget {
			break
		}
		out = append(out, MirrorRemoval{r, RemoveOverBudget, fmt.Sprintf("this machine holds %s of mirrors, the budget is %s", gcBytes(total), gcBytes(lim.Budget))})
		held -= r.SizeBytes
	}
	return out
}
