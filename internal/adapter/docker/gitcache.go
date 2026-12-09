package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// GitFill names the repository whose mirror a task's start fills, and the task whose Box egress proxy fetches it, so
// the forge sees that task's token and no other. Limits gives the free floor and the pack count past which the fill
// runs git gc. Wait bounds the time spent behind another start's fill of the same mirror; zero waits as long as ctx.
type GitFill struct {
	Key    Key
	Images Images
	Repo   domain.Repo
	URL    string
	Limits domain.GitCacheLimits
	Wait   time.Duration
}

// GitMirror is one mirror on this host. Busy says a container, running or stopped, mounts its volume.
type GitMirror struct {
	Volume string
	Row    domain.MirrorRow
	Busy   bool
}

// GitCacheRemoval is what RemoveGitCache did: the repositories whose mirror went and those a container still mounts.
type GitCacheRemoval struct {
	Gone []domain.Repo
	Busy []domain.Repo
}

const (
	gitFillPart = "gitfill"
	gitListName = "-gitlist-"
	gitOwnName  = "-gitown-"
)

// mirrorVolumes keeps a removal from landing between a fill's volume check and the container that pins the volume:
// docker run would then make a fresh volume with no labels, which no listing finds.
var mirrorVolumes sync.Mutex

// gitFillScript fills or refreshes the mirror in the current directory under an exclusive lock. It asks the runner,
// on stdin, whether to go on past the free amount, whether to gc, and for the state file, so those rules stay in
// domain. The state file is moved aside when a refresh starts, so a killed refresh is never read as complete, and is
// written last. With stall above zero git ends a transfer that moved under one byte a second for that many seconds.
// Lines for the runner start with "moor ".
const gitFillScript = `set -eu
url=$1 wait=$2 stall=$3
export http_proxy="$HTTP_PROXY" https_proxy="$HTTPS_PROXY" no_proxy="$NO_PROXY" GIT_SSL_CAINFO="$SSL_CERT_FILE" GIT_TERMINAL_PROMPT=0
if [ "$stall" -gt 0 ]; then export GIT_HTTP_LOW_SPEED_LIMIT=1 GIT_HTTP_LOW_SPEED_TIME="$stall"; fi
exec 9>>moor.lock
if [ "$wait" -gt 0 ]; then
	flock -w "$wait" 9 || { echo "another start was filling the mirror for more than $wait s" >&2; exit 1; }
else flock 9; fi
echo "moor locked"
had=no
if [ -f moor-mirror ]; then had=yes; fi
echo "moor free $(df -B1 --output=avail . | tail -n 1 | tr -d ' ') $had"
read -r go
if [ "$go" != fill ]; then exit 0; fi
find refs -name '*.lock' -type f -delete 2>/dev/null || true
rm -f packed-refs.lock HEAD.lock config.lock shallow.lock objects/pack/tmp_* objects/pack/.tmp-*
if [ -f moor-mirror ]; then mv -f moor-mirror moor-mirror.prev; fi
if [ -f moor-mirror.prev ]; then echo "moor prev $(base64 -w0 moor-mirror.prev)"; fi
if [ ! -f HEAD ]; then git init -q --bare .; fi
git config gc.auto 0
git config maintenance.auto false
git config fetch.writeCommitGraph false
git config remote.origin.url "$url"
git config remote.origin.promisor true
git config remote.origin.partialclonefilter blob:none
git config --replace-all remote.origin.fetch '+refs/heads/*:refs/heads/*'
git config --add remote.origin.fetch '+refs/tags/*:refs/tags/*'
ls objects/pack > moor-packs
GIT_TRACE_PACKET=/tmp/moor-refs git fetch -q --prune --filter=blob:none origin '+refs/heads/*:refs/heads/*' '+refs/tags/*:refs/tags/*' HEAD
def=$(` + defaultBranch + ` /tmp/moor-refs)
if [ -z "$def" ]; then def=$(git ls-remote --symref origin HEAD | sed -n 's|^ref: refs/heads/\([^	]*\)	HEAD$|\1|p'); fi
if [ -z "$def" ]; then echo "the forge named no default branch" >&2; exit 1; fi
git symbolic-ref HEAD "refs/heads/$def"
GIT_NO_LAZY_FETCH=1 git rev-list --objects --no-walk --missing=print HEAD > moor-objects
sed -n 's/^?//p' moor-objects > moor-missing
if [ -s moor-missing ]; then git -c fetch.negotiationAlgorithm=noop fetch -q --no-tags --no-write-fetch-head --filter=blob:none origin --stdin < moor-missing; fi
new=0 packs=0
for p in objects/pack/*.pack; do
	[ -f "$p" ] || continue
	packs=$((packs + 1))
	grep -qxF "${p##*/}" moor-packs || new=$((new + $(stat -c %s "$p")))
done
echo "moor fetched $(git rev-parse HEAD) $def $new $packs"
read -r act
if [ "$act" = gc ]; then git gc -q; fi
cat > moor-mirror.tmp
mv -f moor-mirror.tmp moor-mirror
rm -f moor-mirror.prev moor-packs moor-objects moor-missing
packs=$(ls objects/pack | grep -c '[.]pack$' || true)
echo "moor done $packs $(du -sb . | cut -f1)"`

// FillGitCache fills the repository's mirror, or refreshes it, in a one-shot Box image container on the task's inner
// network, as the Box user, with only that mirror's volume mounted. Two starts of one repository fill once: the
// second waits for the lock and finds nothing to fetch, a hit. A fill that did not finish is a "not used" with git's
// reason, never an error: the start goes on without the mirror. A fill that holds the lock past f.Limits.FillLimit is
// stopped, which frees the lock for the starts behind it. The error is for a request that names no task or
// repository.
func (d *Docker) FillGitCache(ctx context.Context, f GitFill) (domain.GitCacheUse, error) {
	return d.fillFor(ctx, f, d)
}

// fillFor fills the mirror owner names and labels, since a warm build's adapter tidies away all of its own prefix.
func (d *Docker) fillFor(ctx context.Context, f GitFill, owner *Docker) (domain.GitCacheUse, error) {
	if err := checkTask(f.Key.Task); err != nil {
		return domain.GitCacheUse{}, err
	}
	if f.Repo.Host == "" || f.Repo.Path == "" || f.URL == "" {
		return domain.GitCacheUse{}, fmt.Errorf("docker: a git cache fill needs the repository and its URL, got %+v %q", f.Repo, f.URL)
	}
	use, err := d.fillGitCache(ctx, f, owner)
	switch {
	case err != nil && mirrorFault(err.Error()):
		return domain.NewGitCacheBroken("the fill failed in the mirror: " + err.Error()), nil
	case err != nil:
		return domain.NewGitCacheNotUsed(err.Error()), nil
	}
	return use, nil
}

// mirrorFault says git blamed the mirror's own objects, not the forge: each fill fails so until the mirror is removed.
func mirrorFault(reason string) bool {
	for _, s := range []string{"objects/", "bad object", "does not point to a valid object", "is corrupt"} {
		if strings.Contains(reason, s) {
			return true
		}
	}
	return false
}

func (d *Docker) fillGitCache(ctx context.Context, f GitFill, owner *Docker) (domain.GitCacheUse, error) {
	l, err := d.ensureNetworks(ctx, Spec{Key: f.Key})
	if err != nil {
		return domain.GitCacheUse{}, err
	}
	box := f.Images.or(d.cfg.Images).Box
	vol, mount := domain.MirrorVolume(owner.cfg.Prefix, BoxUID, f.Repo), domain.MirrorMount(f.Repo)
	name := d.name(f.Key.Task, gitFillPart)
	args := append([]string{"create", "-i", "--rm", "--name", name, "--label", domain.GitCacheLabel + "=" + domain.MirrorKey(f.Repo)}, d.labels(f.Key, gitFillPart)...)
	args = append(append(args, d.trustArgs(l, volBoxCA)...),
		"--network", d.name(f.Key.Task, netInner), "--user", BoxUID, "--entrypoint", "sh", "-e", "HOME=/tmp",
		"-e", "HTTPS_PROXY=http://x:"+l.boxPass+"@"+l.innerIP(2)+":8080", "-e", "HTTP_PROXY=http://"+l.innerIP(3)+":8081",
		"-e", "NO_PROXY=localhost,127.0.0.1", "-v", vol+":"+mount, "-w", mount, box, "-c", gitFillScript, "sh", f.URL,
		strconv.FormatInt(int64(f.Wait.Seconds()), 10), strconv.FormatInt(int64(f.Limits.FillStall.Seconds()), 10))
	if err := d.pinMirror(ctx, owner, f.Repo, box, name, args); err != nil {
		return domain.GitCacheUse{}, err
	}
	defer func() { _, _ = d.run(context.WithoutCancel(ctx), "rm", "-f", name) }()
	return runFill(ctx, name, f.Limits)
}

// pinMirror makes the mirror's volume when it has none, owned by the Box user, and creates the fill container on it,
// under the lock a removal takes.
func (d *Docker) pinMirror(ctx context.Context, owner *Docker, r domain.Repo, box, name string, create []string) error {
	mirrorVolumes.Lock()
	defer mirrorVolumes.Unlock()
	if err := owner.ensureMirrorVolume(ctx, r, domain.MirrorVolume(owner.cfg.Prefix, BoxUID, r), box); err != nil {
		return err
	}
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return err
	}
	_, err := d.run(ctx, create...)
	return err
}

// ensureMirrorVolume makes the volume, labelled with the repository, and hands its root to the Box user. The lock
// file goes in at once: Docker copies a mount point's root ownership onto a volume still empty at its next mount.
func (d *Docker) ensureMirrorVolume(ctx context.Context, r domain.Repo, vol, box string) error {
	if volumeExists(ctx, vol) {
		return nil
	}
	args := append([]string{"volume", "create", "--label", labelProduct + "=" + d.cfg.Prefix, "--label", domain.GitCacheLabel + "=" + domain.MirrorKey(r)}, d.extraLabels()...)
	if _, err := d.run(ctx, append(args, vol)...); err != nil {
		return err
	}
	own := d.cfg.Prefix + gitOwnName + randomHex()
	_, err := d.run(ctx, "run", "--rm", "--name", own, "--network", "none", "--user", "root", "--entrypoint", "sh", "-v", vol+":/m", box,
		"-c", "touch /m/"+domain.GitCacheLockFile+" && chown -R "+BoxUID+":"+BoxUID+" /m")
	return err
}

func volumeExists(ctx context.Context, vol string) bool {
	return exec.CommandContext(ctx, "docker", "volume", "inspect", vol).Run() == nil
}

func randomHex() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// errFillStopped is why a fill's context ends when the fill held the lock past its limit.
var errFillStopped = errors.New("the fill held the mirror's lock past its limit")

// fillRun is what the fill script reported, line by line. stop ends the fill; bound calls it once the fill has held
// the lock past its limit.
type fillRun struct {
	stop    func()
	bound   *time.Timer
	locked  time.Time
	free    int64
	had     bool
	skipped bool
	prev    *domain.MirrorState
	facts   domain.GitCacheFacts
	state   domain.MirrorState
	done    bool
}

func runFill(ctx context.Context, name string, lim domain.GitCacheLimits) (domain.GitCacheUse, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "start", "-a", "-i", name)
	cmd.Stderr = &errOut
	in, inErr := cmd.StdinPipe()
	out, outErr := cmd.StdoutPipe()
	if err := errors.Join(inErr, outErr); err != nil {
		return domain.GitCacheUse{}, fmt.Errorf("docker start: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return domain.GitCacheUse{}, fmt.Errorf("docker start: %w", err)
	}
	r := &fillRun{stop: func() { cancel(errFillStopped) }}
	perr := r.read(out, in, lim)
	_ = in.Close()
	_, _ = io.Copy(io.Discard, out)
	werr := cmd.Wait()
	if r.bound != nil {
		r.bound.Stop()
	}
	if werr == nil && perr == nil && (r.done || r.skipped) {
		return r.use(), nil
	}
	return domain.GitCacheUse{}, r.failure(context.Cause(ctx), errOut.String(), werr, perr)
}

// failure says why a fill did not finish: its limit, git's last lines, or what ended it.
func (r *fillRun) failure(cause error, stderr string, werr, perr error) error {
	if errors.Is(cause, errFillStopped) {
		return fmt.Errorf("the fill was stopped after %d s, the most it may hold the mirror's lock", int(time.Since(r.locked).Round(time.Second)/time.Second))
	}
	if why := lastLines(stderr, 3); why != "" {
		return errors.New(why)
	}
	if err := errors.Join(werr, perr); err != nil {
		return fmt.Errorf("the fill stopped before it finished: %w", err)
	}
	return errors.New("the fill stopped before it finished")
}

// limit stops the fill once it has held the lock for d, from when it took it; zero sets no limit.
func (r *fillRun) limit(d time.Duration) {
	switch {
	case d <= 0:
	case r.bound == nil:
		r.bound = time.AfterFunc(d-time.Since(r.locked), r.stop)
	default:
		r.bound.Reset(d - time.Since(r.locked))
	}
}

func (r *fillRun) read(out io.Reader, in io.WriteCloser, lim domain.GitCacheLimits) error {
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "moor ")
		if !ok {
			continue
		}
		if err := r.line(strings.Fields(rest), in, lim); err != nil {
			return fmt.Errorf("read the fill's line %q: %w", sc.Text(), err)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read the fill: %w", err)
	}
	return nil
}

func (r *fillRun) line(f []string, in io.WriteCloser, lim domain.GitCacheLimits) error {
	switch {
	case len(f) == 1 && f[0] == "locked":
		r.locked = time.Now()
		r.limit(lim.FillLimit(0))
	case len(f) == 3 && f[0] == "free":
		return r.decide(f[1:], in, lim)
	case len(f) == 2 && f[0] == "prev":
		if r.prev = parseState(f[1]); r.prev != nil {
			r.limit(lim.FillLimit(r.prev.FirstFillSeconds))
		}
	case len(f) == 5 && f[0] == "fetched":
		return r.fetched(f[1:], in, lim)
	case len(f) == 3 && f[0] == "done":
		n, err := numbers(f[1:])
		if err != nil {
			return err
		}
		r.facts.Packs, r.facts.SizeBytes, r.done = int(n[0]), n[1], true
	}
	return nil
}

func numbers(fields []string) ([]int64, error) {
	out := make([]int64, len(fields))
	for i, s := range fields {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("not a number: %w", err)
		}
		out[i] = n
	}
	return out, nil
}

// decide answers whether to go on past the free amount; the floor is domain's rule.
func (r *fillRun) decide(f []string, in io.Writer, lim domain.GitCacheLimits) error {
	n, err := numbers(f[:1])
	if err != nil {
		return err
	}
	r.free, r.had, r.skipped = n[0], f[1] == "yes", lim.LowOnSpace(n[0])
	answer := "fill\n"
	if r.skipped {
		answer = "skip\n"
	}
	return write(in, answer)
}

func write(in io.Writer, text string) error {
	if _, err := io.WriteString(in, text); err != nil {
		return fmt.Errorf("answer the fill: %w", err)
	}
	return nil
}

// parseState reads a state file the script sent as base64; nil when it is not one.
func parseState(b64 string) *domain.MirrorState {
	text, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	s, err := domain.ParseMirrorState(string(text))
	if err != nil {
		return nil
	}
	return &s
}

// fetched records what the fetch brought, answers whether to gc, and sends the state file, which the script writes last.
func (r *fillRun) fetched(f []string, in io.WriteCloser, lim domain.GitCacheLimits) error {
	n, err := numbers(f[2:])
	if err != nil {
		return err
	}
	now := time.Now()
	r.facts = domain.GitCacheFacts{Branch: f[1], Tip: domain.Commit(f[0]), FillSeconds: now.Sub(r.locked).Seconds(), FillBytes: n[0], Packs: int(n[1])}
	r.state = domain.MirrorState{Branch: f[1], Tip: domain.Commit(f[0]), FirstFillSeconds: r.facts.FillSeconds, FilledAt: now, RefreshedAt: now}
	if r.prev != nil {
		r.state.FirstFillSeconds, r.state.FilledAt = r.prev.FirstFillSeconds, r.prev.FilledAt
	}
	r.facts.FirstFillSeconds = r.state.FirstFillSeconds
	act := "keep\n"
	if lim.TooManyPacks(r.facts.Packs) {
		act = "gc\n"
	}
	if err := write(in, act+r.state.Encode()); err != nil {
		return err
	}
	if err := in.Close(); err != nil {
		return fmt.Errorf("close the fill's input: %w", err)
	}
	return nil
}

// use is the start's outcome: a mirror that was complete and gained no pack is a hit; one that was complete, or was
// cut off mid-refresh, is refreshed; any other is a first fill.
func (r *fillRun) use() domain.GitCacheUse {
	switch {
	case r.skipped:
		return domain.NewGitCacheSkipped(r.free, r.had)
	case r.had && r.facts.FillBytes == 0:
		return domain.NewGitCacheHit(r.facts)
	case r.had || r.prev != nil:
		return domain.NewGitCacheRefreshed(r.facts)
	}
	return domain.NewGitCacheFilled(r.facts)
}

const gitListScript = `for m in /m/*; do
	s=-
	if [ -f "$m/moor-mirror" ]; then s=$(base64 -w0 "$m/moor-mirror"); fi
	echo "${m##*/} $(ls "$m/objects/pack" 2>/dev/null | grep -c '[.]pack$') $(du -sb "$m" | cut -f1) $s"
done`

// ListGitCache reports each mirror of this prefix and the Box uid: its repository, size, packs and the times its state file holds,
// the last refresh standing for the last use, since each start refreshes. A mirror with no state file that no fill
// holds is reported with that failure. Busy is checked before the one container that reads them all starts.
func (d *Docker) ListGitCache(ctx context.Context) ([]GitMirror, error) {
	vols, err := d.lines(ctx, "volume", "ls", "-q", "--filter", "label="+labelProduct+"="+d.cfg.Prefix, "--filter", "label="+domain.GitCacheLabel)
	if err != nil || len(vols) == 0 {
		return nil, err
	}
	got, err := d.inspect(ctx, "volume", vols)
	if err != nil {
		return nil, err
	}
	mirrors := make([]GitMirror, 0, len(got))
	args := []string{"run", "--rm", "--name", d.cfg.Prefix + gitListName + randomHex(), "--network", "none", "--user", BoxUID, "--entrypoint", "sh"}
	for i, v := range got {
		repo, ok := d.ownMirror(v)
		if !ok {
			continue
		}
		busy, err := d.mirrorBusy(ctx, v.Name)
		if err != nil {
			return nil, err
		}
		mirrors = append(mirrors, GitMirror{Volume: v.Name, Row: domain.MirrorRow{Repo: repo}, Busy: busy})
		args = append(args, "-v", v.Name+":/m/"+strconv.Itoa(i)+":ro")
	}
	if len(mirrors) == 0 {
		return nil, nil
	}
	out, err := d.run(ctx, append(args, d.cfg.Images.Box, "-c", gitListScript)...)
	if err != nil {
		return nil, err
	}
	return readMirrors(mirrors, got, out), nil
}

// ownMirror reads the repository of a mirror volume this prefix and the Box uid filled.
func (d *Docker) ownMirror(v inspected) (domain.Repo, bool) {
	if !strings.HasPrefix(v.Name, domain.MirrorVolumePrefix(d.cfg.Prefix, BoxUID)) {
		return domain.Repo{}, false
	}
	return domain.RepoOfMirrorKey(v.Labels[domain.GitCacheLabel])
}

func readMirrors(mirrors []GitMirror, vols []inspected, out string) []GitMirror {
	byVol := map[string]*GitMirror{}
	for i := range mirrors {
		byVol[mirrors[i].Volume] = &mirrors[i]
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 4 {
			continue
		}
		i, err := strconv.Atoi(f[0])
		if err != nil || i >= len(vols) || byVol[vols[i].Name] == nil {
			continue
		}
		m := byVol[vols[i].Name]
		m.Row.Packs, _ = strconv.Atoi(f[1])
		m.Row.SizeBytes, _ = strconv.ParseInt(f[2], 10, 64)
		if s := parseState(f[3]); s != nil {
			m.Row.Branch, m.Row.Tip, m.Row.FirstFillSeconds = s.Branch, s.Tip, s.FirstFillSeconds
			m.Row.FilledAt, m.Row.RefreshedAt, m.Row.UsedAt = s.FilledAt, s.RefreshedAt, s.RefreshedAt
		} else if !m.Busy {
			m.Row.Failure = "the mirror has no complete fill: the last fill stopped before it finished"
		}
	}
	return mirrors
}

// mirrorBusy says whether a container, stopped ones too, mounts the volume, leaving out the listing containers.
func (d *Docker) mirrorBusy(ctx context.Context, vol string) (bool, error) {
	names, err := d.lines(ctx, "ps", "-a", "--format", "{{.Names}}", "--filter", "volume="+vol)
	if err != nil {
		return false, err
	}
	for _, n := range names {
		if !strings.HasPrefix(n, d.cfg.Prefix+gitListName) {
			return true, nil
		}
	}
	return false, nil
}
