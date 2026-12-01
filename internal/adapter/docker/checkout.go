package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// Checkout is what a task's Box checks out: the clone URL, the forge's host name, the ref to fetch first and the
// commit. An empty commit is the tip of the default branch.
type Checkout struct {
	URL, Host, Ref, Commit string
}

// checkoutScript checks the task's repository out in /workspace with plain git, through the Box egress proxy, which
// adds the forge credential on the wire. The Box user's git config sends SSH URLs, submodules' too, over HTTPS: the proxy adds
// it there as well. Any other SSH or git:// URL is refused at once, naming it, since the Box has no route for it. That config
// is written before the marker is looked at, so a Box that finds the work tree a reader container checked out gets it
// too. LFS files stay pointers: no filter runs on a checkout. The marker, written last, makes a repeat keep the work tree
// as it is and say what the first run checked out. A run cut short before the marker held no work, since the session starts only after it, so the next
// run starts afresh. The clone is blobless: all commits and trees, and a file's content only once a checkout, diff or
// blame reads it, which git then fetches through the same proxy rules. A forge that ignores the filter sends it all.
const checkoutScript = `set -eu
url=$1 host=$2 ref=$3 commit=$4
export http_proxy="$HTTP_PROXY" https_proxy="$HTTPS_PROXY" no_proxy="$NO_PROXY" GIT_SSL_CAINFO="$SSL_CERT_FILE" GIT_TERMINAL_PROMPT=0 GIT_LFS_SKIP_SMUDGE=1
cd /workspace
forge="url.${url%/*/*}/.insteadOf"
git config --global --unset-all "$forge" || true
git config --global --add "$forge" "git@$host:"
git config --global --add "$forge" "ssh://git@$host/"
git config --global protocol.ssh.allow never
git config --global protocol.git.allow never
if [ -f .git/moor-checkout ]; then cat .git/moor-checkout; exit 0; fi
rm -rf .git
git init -q
git remote add origin "$url"
git fetch -q --filter=blob:none origin
git remote set-head origin -a >/dev/null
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
git submodule -q update --init --recursive --filter=blob:none
echo "$what at $(git rev-parse --short=12 HEAD)" > .git/moor-checkout
cat .git/moor-checkout`

// Checkout checks the repository out in the task's Box n as the Box user, once: a work tree checked out before, by
// any Box, is kept, and Checkout gives what was checked out then, such as "main at 5f0e2b19c4d7". A failure gives
// git's own last lines, which say why.
func (d *Docker) Checkout(ctx context.Context, t domain.TaskID, n domain.BoxName, c Checkout) (string, error) {
	if err := checkTask(t); err != nil {
		return "", err
	}
	return runCheckout(ctx, checkoutArgs(d.name(t, n.Part()), c))
}

// reader is the one-shot container that checks a task's repository out before the task has a Box.
const reader = "reader"

// ReaderCheckout checks the repository out before the task has a Box, in a one-shot Box image container on the inner
// network, as the Box user; the Box's Checkout later finds its marker. A reader an earlier runner left wrote no marker.
func (d *Docker) ReaderCheckout(ctx context.Context, k Key, im Images, c Checkout) (string, error) {
	if err := checkTask(k.Task); err != nil {
		return "", err
	}
	l, err := d.ensureNetworks(ctx, Spec{Key: k})
	if err != nil {
		return "", err
	}
	name := d.name(k.Task, reader)
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return "", err
	}
	args := append([]string{"run", "--rm", "--name", name}, d.labels(k, reader)...)
	args = append(append(args, d.trustArgs(l, volBoxCA)...),
		"--network", d.name(k.Task, netInner), "--user", "1000", "--entrypoint", "sh", "-e", "HOME=/tmp",
		"-e", "HTTPS_PROXY=http://x:"+l.boxPass+"@"+l.innerIP(2)+":8080", "-e", "HTTP_PROXY=http://"+l.innerIP(3)+":8081",
		"-e", "NO_PROXY=localhost,127.0.0.1", "-v", d.name(k.Task, volWorkspace)+":/workspace",
		im.or(d.cfg.Images).Box, "-c", checkoutScript, "sh", c.URL, c.Host, c.Ref, c.Commit)
	return runCheckout(ctx, args)
}

// runCheckout runs docker with args and gives what the checkout script printed, or git's own last lines as the error.
func runCheckout(ctx context.Context, args []string) (string, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := checkoutFailure(errOut.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", fmt.Errorf("docker exec: %w", err)
	}
	return strings.TrimSpace(out.String()), nil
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
	out, err := boxScript(ctx, d.name(t, string(Desk)), resumedScript)
	if err != nil {
		return 0, fmt.Errorf("count the resumed starts: %w", err)
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("count the resumed starts: %q: %w", out, err)
	}
	return n, nil
}

// checkoutArgs run the checkout under a lock on the work tree, which every Box of the task shares. An exec outlives the
// runner that started it, so a runner that restarted mid-checkout finds the earlier run still going: this one waits
// for it, then finds its marker.
func checkoutArgs(box string, c Checkout) []string {
	return []string{"exec", "-u", "1000", box, "flock", "/workspace", "sh", "-c", checkoutScript, "sh", c.URL, c.Host, c.Ref, c.Commit}
}

// checkoutFailure leads with the proxy's Settings advice on its own line, and cuts git at its submodule retry, which repeats.
func checkoutFailure(stderr string) string {
	first, _, _ := strings.Cut(stderr, ". Retry scheduled")
	if first != stderr {
		first += ". Retry scheduled"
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
