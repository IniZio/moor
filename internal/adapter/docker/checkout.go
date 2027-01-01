package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Checkout is what a task's Box checks out: the clone URL, the forge's host name, the ref to fetch first and the
// commit. An empty commit is the tip of the default branch. Mirror names the repository whose mirror on this machine a
// reader checkout borrows objects from, none when zero. MirrorBound is the most it may fetch from the forge with the
// mirror in place before the mirror counts as not used; zero turns that rule off.
type Checkout struct {
	URL, Host, Ref, Commit string
	// Dir is the work tree's directory below /workspace, empty for /workspace itself.
	Dir string
	// Guard refuses a directory that holds anything moor did not check out, as a Box a person holds may, and leaves it.
	Guard       bool
	Mirror      domain.Repo
	MirrorBound int64
	// Name and Email are the identity the tree's own git config gets at each start, none when empty.
	Name, Email string
}

// CheckedOut is what a checkout gives: what was checked out, such as "main at 5f0e2b19c4d7", the whole hash of the
// commit the work tree is at, and how it used the mirror, zero when none was asked for or the work tree was checked out before.
// Kept says the work tree was checked out before and a setup line ended in it, which its .git/moor-setup-exit tells.
type CheckedOut struct {
	What   string
	Head   string
	Mirror domain.MirrorCheckout
	Kept   bool
}

// defaultBranch names the default branch from the packet trace of a fetch that also asked for HEAD, so the fetch's one
// ref listing serves both; it prints nothing when the forge sent no symref, and the script then asks for it apart.
const defaultBranch = `sed -n -e 's|.*< [0-9a-f]* HEAD symref-target:refs/heads/||' -e T -e 'p;q'`

// mirrorUntrusted is the script's exit when the mirror was in place but git named it or the forge sent more than the
// bound: the work tree may lean on a broken mirror, so the checkout is done again without it.
const mirrorUntrusted = 3

// treeRefused is the script's exit 4, when guard found a directory moor did not check out; its stderr is the sentence.
const treeRefused = 4

// checkoutScript checks the task's repository out in /workspace with plain git, through the Box egress proxy, which
// adds the forge credential on the wire. The Box user's git config sends SSH URLs, submodules' too, over HTTPS: the proxy adds
// it there as well. Any other SSH or git:// URL is refused at once, naming it, since the Box has no route for it. That config
// is written before the marker is looked at, so a Box that finds the work tree a reader container checked out gets it
// too, and so is the starter's identity in the tree's own config, as the starter of a kept tree may differ. LFS files stay pointers: no filter runs on a checkout. The marker, written last, makes a repeat keep the work tree
// as it is and say what the first run checked out. A run cut short before the marker held no work, since the session starts only after it, so the next
// run starts afresh. The clone is blobless: all commits and trees, and a file's content only once a checkout, diff or
// blame reads it, which git then fetches through the same proxy rules. A forge that ignores the filter sends it all.
// A submodule whose fetch the proxy refuses with domain.LeftOutHeader, one the task's read set left out, stays
// an empty directory, and .git/moor-left-out beside the marker names it, so the marker's line stays "<what> at <commit>" for setup to read. Any other failed submodule fails the checkout. Each url .gitmodules gives
// is data: one moor would not fetch, such as one that starts with "-", fails the checkout before git sees it, and the
// mark counts only as a header of the probe's own 403, never in a url or a body.
// With a mirror mounted read-only, git borrows its objects through an alternates file during the fetch, then copies its
// packs in under the fill's lock taken shared, so the task's .git needs no mirror after. Git's stderr is kept to look for
// the mirror's path: a broken mirror often exits 0 and quietly fetches everything from the forge. With guard, a directory
// that holds anything but a checkout moor began is refused and left as it is, as a Box a person holds may hold their own.
const checkoutScript = `set -eu
url=$1 host=$2 ref=$3 commit=$4 mirror=${5:-} bound=${6:-0} dir=${7:-} guard=${8:-} gname=${9:-} gemail=${10:-}
ident() { if [ -n "$gname" ]; then git config user.name "$gname"; fi; if [ -n "$gemail" ]; then git config user.email "$gemail"; fi; }
export http_proxy="$HTTP_PROXY" https_proxy="$HTTPS_PROXY" no_proxy="$NO_PROXY" GIT_SSL_CAINFO="$SSL_CERT_FILE" GIT_TERMINAL_PROMPT=0 GIT_LFS_SKIP_SMUDGE=1
mkdir -p "/workspace/$dir"
cd "/workspace/$dir"
exec 7<.
flock 7
if [ -n "$guard" ] && [ ! -f .git/moor-checkout ] && [ ! -f .git/moor-begun ] && [ -n "$(ls -A)" ]; then
	if [ -e .git ]; then echo "/workspace/$dir in this Box holds a checkout that moor did not make. Move or remove it, or start the task in another Box." >&2
	else echo "/workspace/$dir in this Box holds files that moor did not check out. Move or remove them, or start the task in another Box." >&2; fi
	exit 4
fi
forge="url.${url%/*/*}/.insteadOf"
git config --global --unset-all "$forge" || true
git config --global --add "$forge" "git@$host:"
git config --global --add "$forge" "ssh://git@$host/"
git config --global protocol.ssh.allow never
git config --global protocol.git.allow never
if [ -f .git/moor-checkout ]; then ident; [ ! -f .git/moor-setup-exit ] || echo moor-kept; echo "moor-head $(git rev-parse HEAD)"; echo "$(cat .git/moor-checkout)$(cat .git/moor-left-out 2>/dev/null)"; exit 0; fi
if [ -n "$mirror" ]; then
	exec 3>&2 2>/tmp/moor-checkout.err
	trap 'cat /tmp/moor-checkout.err >&3' EXIT
fi
rm -rf .git
git init -q
ident
: >.git/moor-begun
if [ -n "$mirror" ]; then
	if [ -f "$mirror/moor-mirror" ]; then echo "$mirror/objects" >.git/objects/info/alternates
	else echo "moor: $mirror holds no finished mirror" >&2; fi
fi
git remote add origin "$url"
GIT_TRACE_PACKET=/tmp/moor-refs git fetch -q --filter=blob:none origin '+refs/heads/*:refs/remotes/origin/*' HEAD
def=$(` + defaultBranch + ` /tmp/moor-refs)
rm -f /tmp/moor-refs
if [ -n "$def" ]; then git symbolic-ref refs/remotes/origin/HEAD "refs/remotes/origin/$def"
else git remote set-head origin -a >/dev/null; fi
if [ -n "$ref" ]; then git fetch -q --filter=blob:none origin "$ref"; fi
if [ -n "$commit" ]; then
	git checkout -q -f --detach "$commit"
	what=${ref:-$commit}
	what=${what#refs/}
else
	what=$(git symbolic-ref --short refs/remotes/origin/HEAD)
	what=${what#origin/}
	git checkout -q -f -B "$what" "origin/$what"
fi
git submodule -q init
left='' nl='
'
git config -z --name-only --get-regexp '^submodule\..*\.url$' | tr '\0' '\n' >/tmp/moor-subs || true
while IFS= read -r key; do
	u=$(git config --get -- "$key"; echo .)
	u=${u%.} && u=${u%"$nl"}
	if [ "$(git config --get -- "${key%.url}.update" || :)" = none ]; then continue; fi
	case $u in
	-* | *[!A-Za-z0-9._~:/@%+-]*) ;;
	http://?*/?* | https://?*/?* | ssh://?*/?*) u=ok:$u ;;
	*/*@* | *://* | *@*/*:*) ;;
	[A-Za-z0-9_]*@*:*/*) u=ok:$u ;;
	esac
	if [ "${u#ok:}" = "$u" ]; then
		echo "moor: the url of $(printf %s "$key" | tr -cd 'A-Za-z0-9._/-') is not one moor fetches" >&2
		exit 1
	fi
	u=${u#ok:}
	: >/tmp/moor-probe
	if ! GIT_TRACE_BARE=1 GIT_TRACE_CURL=/tmp/moor-probe git ls-remote -q -- "$u" HEAD >/dev/null 2>&1 </dev/null &&
		awk '/^<= Recv header: HTTP\//{f = $5 == "403"; m = 0} f && index($0, "<= Recv header: ") == 1 && index(tolower(substr($0, 17)), tolower("` + domain.LeftOutHeader + `:")) == 1{m = 1} END{exit !m}' /tmp/moor-probe; then
		git config -- "${key%.url}.update" none
		r=${u%.git} o=${u%/*}
		left="${left:+$left, }${o##*[/:]}/${r##*/}"
	fi
	rm -f /tmp/moor-probe
done </tmp/moor-subs
git submodule -q update --init --recursive --filter=blob:none
fetched=$(find .git/objects -type f ! -path '*/info/*' -printf '%s\n' | awk '{s += $1} END {print s + 0}')
echo "moor-fetched $fetched"
if [ -f .git/objects/info/alternates ]; then
	if grep -qF "$mirror" /tmp/moor-checkout.err; then exit 3; fi
	if [ "$bound" -gt 0 ] && [ "$fetched" -gt "$bound" ]; then
		echo "moor: fetched $fetched bytes from the forge with $mirror in place, over the bound of $bound" >&2
		exit 3
	fi
	exec 9<"$mirror/moor.lock"
	flock -s -w 300 9 || { echo "moor: waited 300 s for the shared lock on $mirror/moor.lock" >&2; exit 3; }
	for p in "$mirror"/objects/pack/pack-*.pack; do
		b=${p%.pack}
		cp "$p" "$b.idx" .git/objects/pack/
		for x in rev promisor; do if [ -f "$b.$x" ]; then cp "$b.$x" .git/objects/pack/; fi; done
	done
	exec 9<&-
	rm .git/objects/info/alternates
fi
if [ -n "$left" ]; then echo "` + domain.LeftOutLead + `$left` + domain.LeftOutTail + `" >.git/moor-left-out; fi
echo "$what at $(git rev-parse --short=12 HEAD)" >.git/moor-checkout
echo "moor-head $(git rev-parse HEAD)"
echo "$(cat .git/moor-checkout)$(cat .git/moor-left-out 2>/dev/null)"`

// Checkout checks the repository out in the task's Box n as the Box user, once: a work tree checked out before, by
// any Box, is kept, and Checkout gives what was checked out then, such as "main at 5f0e2b19c4d7". A failure gives
// git's own last lines, which say why.
func (d *Docker) Checkout(ctx context.Context, t domain.TaskID, n domain.BoxName, c Checkout) (CheckedOut, error) {
	if err := checkTask(t); err != nil {
		return CheckedOut{}, err
	}
	return d.runCheckout(ctx, d.checkoutArgs(d.name(t, n.Part()), c)).out()
}

// reader is the one-shot container that checks a task's repository out before the task has a Box.
const reader = "reader"

// ReaderCheckout checks the repository out before the task has a Box, in a one-shot Box image container on the inner
// network, as the Box user; the Box's Checkout later finds its marker. A reader an earlier runner left wrote no marker.
// With c.Mirror set, the reader alone mounts that repository's mirror, read-only; a checkout the mirror spoiled is done
// once more without it, and the result says how the mirror did.
func (d *Docker) ReaderCheckout(ctx context.Context, k Key, im Images, c Checkout) (CheckedOut, error) {
	if err := checkTask(k.Task); err != nil {
		return CheckedOut{}, err
	}
	var volume string
	if c.Mirror.Host != "" {
		volume = domain.MirrorVolume(d.cfg.Prefix, d.uid(), c.Mirror)
	}
	return d.readerCheckout(ctx, k, im, c, volume)
}

// readerCheckout takes the mirror's volume by name, since a warm build's adapter has a prefix of its own.
func (d *Docker) readerCheckout(ctx context.Context, k Key, im Images, c Checkout, volume string) (CheckedOut, error) {
	l, err := d.ensureNetworks(ctx, Spec{Key: k})
	if err != nil {
		return CheckedOut{}, err
	}
	plain := func() (CheckedOut, error) { return d.runReader(ctx, k, l, im, c, mirrorMount{}).out() }
	if volume == "" {
		return plain()
	}
	mc := domain.MirrorCheckout{MirrorPath: domain.MirrorMount(c.Mirror)}
	if _, err := d.run(ctx, "volume", "inspect", "--format", "{{.Name}}", volume); err != nil {
		mc.Stderr = fmt.Sprintf("moor: no mirror volume %s for %s: %v", volume, mc.MirrorPath, err)
		got, err := plain()
		got.Mirror = mc
		return got, err
	}
	began := time.Now()
	r := d.runReader(ctx, k, l, im, c, mirrorMount{volume, mc.MirrorPath})
	mc.Seconds, mc.FetchedBytes, mc.Stderr = time.Since(began).Seconds(), r.fetched, r.stderr
	if r.err == nil {
		got, _ := r.out()
		got.Mirror = mc
		return got, nil
	}
	mc.Failed = r.exit != mirrorUntrusted
	got, err := plain()
	got.Mirror = mc
	return got, err
}

// mirrorMount is a mirror volume and where the reader mounts it; zero mounts none.
type mirrorMount struct{ volume, path string }

func (d *Docker) runReader(ctx context.Context, k Key, l layout, im Images, c Checkout, m mirrorMount) checkoutRun {
	name := d.name(k.Task, readerOf(c.Dir))
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return checkoutRun{exit: -1, err: err}
	}
	args := append(d.readerArgsAs(k, l, im, m, name), "-c", checkoutScript, "sh", c.URL, c.Host, c.Ref, c.Commit, m.path, strconv.FormatInt(c.MirrorBound, 10), c.Dir, c.guard(), c.Name, c.Email)
	return d.runCheckout(ctx, args)
}

// readerArgs run the reader up to its image: the Box user on the inner network through the Box proxy, the work tree, and
// the mirror read-only when one is named. The desk and the Boxes never mount it.
func (d *Docker) readerArgs(k Key, l layout, im Images, m mirrorMount) []string {
	return d.readerArgsAs(k, l, im, m, d.name(k.Task, reader))
}

func (d *Docker) readerArgsAs(k Key, l layout, im Images, m mirrorMount, name string) []string {
	args := append([]string{"run", "--rm", "--name", name}, d.labels(k, reader)...)
	args = append(append(args, d.trustArgs(l, volBoxCA)...),
		"--network", d.name(k.Task, netInner), "--user", d.uid(), "--entrypoint", "sh", "-e", "HOME=/tmp",
		"-e", "HTTPS_PROXY=http://x:"+l.boxPass+"@"+l.innerIP(2)+":8080", "-e", "HTTP_PROXY=http://"+l.innerIP(3)+":8081",
		"-e", "NO_PROXY=localhost,127.0.0.1", "-v", d.name(k.Task, volWorkspace)+":/workspace")
	if m.volume != "" {
		args = append(args, "-v", m.volume+":"+m.path+":ro")
	}
	return append(args, im.or(d.cfg.Images).Box)
}

// checkoutRun is one run of the checkout script: what it checked out, the bytes its .git took from the forge, git's
// stderr and the exit, which is -1 when docker did not run it.
type checkoutRun struct {
	what    string
	head    string
	kept    bool
	fetched int64
	stderr  string
	exit    int
	err     error
}

func (r checkoutRun) out() (CheckedOut, error) {
	return CheckedOut{What: r.what, Head: r.head, Kept: r.kept}, r.err
}

// parse reads moor's own lines of a checkout's output into r, and gives the others.
func (r *checkoutRun) parse(out string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		n, fetched := strings.CutPrefix(l, "moor-fetched ")
		h, head := strings.CutPrefix(l, "moor-head ")
		switch {
		case fetched:
			r.fetched, _ = strconv.ParseInt(n, 10, 64)
		case head:
			r.head = h
		case l == "moor-kept":
			r.kept = true
		default:
			lines = append(lines, l)
		}
	}
	return lines
}

// runCheckout runs docker with args. Its error is git's own last lines when there are any.
func (d *Docker) runCheckout(ctx context.Context, args []string) checkoutRun {
	var out, errOut bytes.Buffer
	cmd := d.command(ctx, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	r := checkoutRun{stderr: errOut.String()}
	lines := r.parse(out.String())
	if err == nil {
		r.what = strings.TrimSpace(strings.Join(lines, "\n"))
		return r
	}
	r.exit = -1
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
		r.exit = ee.ExitCode()
	}
	if r.exit == treeRefused {
		r.err = &domain.StartRefusedError{Reason: strings.TrimSpace(r.stderr)}
	} else if msg := checkoutFailure(r.stderr); msg != "" {
		r.err = errors.New(msg)
	} else {
		r.err = fmt.Errorf("docker exec: %w", err)
	}
	return r
}

const resumedScript = `n=$(cat /tmp/moor-start-resumed 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" >/tmp/moor-start-resumed
echo "$n"`

// Resumed records in the desk that a start of the task carries on from an earlier runner, and gives how many times
// that happened. The desk holds it since a task starts with no Box.
func (d *Docker) Resumed(ctx context.Context, t domain.TaskID) (int, error) {
	if err := checkTask(t); err != nil {
		return 0, err
	}
	out, err := d.boxScript(ctx, d.name(t, string(Desk)), resumedScript)
	if err != nil {
		return 0, fmt.Errorf("count the resumed starts: %w", err)
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("count the resumed starts: %q: %w", out, err)
	}
	return n, nil
}

// checkoutArgs run the checkout, which takes a lock on its work tree that every Box and reader of the task takes too. An
// exec outlives the runner that started it, so a runner that restarted mid-checkout finds the earlier run still going:
// this one waits for it, then finds its marker. Its git runs in the Box's group work, as the repository decides how much
// memory it takes.
func (d *Docker) checkoutArgs(box string, c Checkout) []string {
	return []string{"exec", "-u", d.uid(), box, "sh", "-c", IntoWork + "\n" + checkoutScript, "sh", c.URL, c.Host, c.Ref, c.Commit, "", "0", c.Dir, c.guard(), c.Name, c.Email}
}

func (c Checkout) guard() string {
	if c.Guard {
		return "guard"
	}
	return ""
}

// readerOf is the reader container of the work tree in dir, so the readers of several repositories run at once.
func readerOf(dir string) string {
	if dir == "" {
		return reader
	}
	return reader + "-" + dir
}

// checkoutFailure leads with the proxy's Settings advice on its own line, and cuts git at its submodule retry, which repeats.
func checkoutFailure(stderr string) string {
	first, _, _ := strings.Cut(stderr, ". Retry scheduled")
	if first != stderr {
		first += ". Retry scheduled"
	}
	if refused, ok := domain.ForgeRefusalIn(first); ok {
		return refused
	}
	git := lastLines(first, 5)
	for _, l := range strings.Split(first, "\n") {
		advice, ok := strings.CutPrefix(strings.TrimSpace(l), "remote: ")
		if _, settings := domain.ListAdvice(advice); ok && settings {
			return submoduleOf(first) + advice + "\n" + git
		}
	}
	return git
}

func submoduleOf(stderr string) string {
	_, rest, ok := strings.Cut(stderr, "into submodule path '/workspace/")
	path, _, closed := strings.Cut(rest, "'")
	if !ok || !closed || path == "" {
		return ""
	}
	return "submodule " + path + ": "
}

// lastLines keeps the last n lines of text that are not blank, joined by "; " so they read as one reason.
func lastLines(text string, n int) string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines[max(0, len(lines)-n):], "; ")
}
