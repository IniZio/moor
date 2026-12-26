package docker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// WarmBuild is what BuildWarm builds from. Task names the build to the Box egress proxy, which reads its policy.
type WarmBuild struct {
	Key              string
	Task             domain.TaskID
	Checkout         Checkout
	Setup            string
	Patches          []Patch
	Portal, BoxToken string
	Images           Images
	// GitCache and GitCacheWait are the limits and the lock wait of the fill of Checkout.Mirror, made before the checkout.
	GitCache     domain.GitCacheLimits
	GitCacheWait time.Duration
	// BoxEnv are the settings' Box variables. The build Box gets them as a task's Box does, so the state's setup record
	// holds the variables a task's Box has. EtcHosts are what CheckWarm gives its Box, as a task's Box has them.
	BoxEnv   []domain.EnvVar
	EtcHosts []domain.EtcHost
}

type Patch struct{ Name, Diff string }

// runtimeEnv are the variables the build Box got for its own network, its proxy password among them. The commit
// empties them, and each Box from the image sets its own.
var runtimeEnv = []string{"HTTPS_PROXY", "HTTP_PROXY", "BOX_DNS"}

const (
	labelWarm       = "moor.warm"
	labelWarmCommit = "moor.warm.commit"
	labelWarmBuilt  = "moor.warm.built"
	cleanupWait     = 2 * time.Minute
	buildKeep       = 200
)

// warmNames are the image and golden volume of the warm state of key, named by a hash, so that any key names them.
func (d *Docker) warmNames(key string) (image, volume string) {
	sum := sha256.Sum256([]byte(key))
	h := hex.EncodeToString(sum[:8])
	return d.cfg.Prefix + "-warm:" + h, d.cfg.Prefix + "-warm-" + h
}

// BuildWarm builds the warm state of b.Key, one at a time. A ready key gives its state at once. A failed build removes
// what it made and gives the failing step's last lines. The checkout is a volume, so the image does not hold it.
func (d *Docker) BuildWarm(ctx context.Context, b WarmBuild) (domain.WarmState, error) {
	built, err := d.BuildWarmOutput(ctx, b)
	return built.State, err
}

// WarmBuilt is what a warm build gives: its state, the tail of the setup line's output and how its checkout used the
// mirror. A key that was ready before has no output and no checkout.
type WarmBuilt struct {
	State    domain.WarmState
	Output   string
	GitCache domain.GitCacheUse
}

// BuildWarmOutput is BuildWarm with the setup line's output and the checkout's use of the mirror. A failure is an
// *OutputError when setup failed.
func (d *Docker) BuildWarmOutput(ctx context.Context, b WarmBuild) (WarmBuilt, error) {
	if err := checkTask(b.Task); err != nil {
		return WarmBuilt{}, err
	}
	if err := d.lockWarming(ctx); err != nil {
		return WarmBuilt{}, err
	}
	defer d.warming.Unlock()
	image, volume := d.warmNames(b.Key)
	if ws, ok := d.readyWarm(ctx, b.Key, image, volume); ok {
		return WarmBuilt{State: ws}, nil
	}
	bd := d.builder()
	if _, err := bd.clear(ctx); err != nil {
		return WarmBuilt{}, err
	}
	if _, err := d.run(ctx, "volume", "rm", "-f", volume); err != nil {
		return WarmBuilt{}, err
	}
	built, err := d.build(ctx, bd, b, image, volume)
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupWait)
	defer cancel()
	if _, cerr := bd.clear(cctx); cerr != nil && err == nil {
		return built, cerr
	}
	if err != nil {
		_, _ = d.run(cctx, "volume", "rm", "-f", volume)
		return WarmBuilt{}, err
	}
	return built, nil
}

// lockWarming takes warming, whose holder may keep it for hours, unless ctx ends first.
func (d *Docker) lockWarming(ctx context.Context) error {
	for !d.warming.TryLock() {
		select {
		case <-ctx.Done():
			return fmt.Errorf("docker: wait for the warm work under way: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

func (d *Docker) build(ctx context.Context, bd *Docker, b WarmBuild, image, volume string) (WarmBuilt, error) {
	if err := d.createGolden(ctx, b.Key, volume); err != nil {
		return WarmBuilt{}, err
	}
	box, commit, output, use, err := bd.prepare(ctx, b, volume, d)
	if err != nil {
		return WarmBuilt{}, err
	}
	ws, err := d.saveBox(ctx, setBox{d: bd, key: Key{Task: b.Task, Run: 1, Gen: 1}, name: box, commit: commit, from: b.Checkout}, b.Key)
	if err != nil {
		return WarmBuilt{}, err
	}
	return WarmBuilt{State: ws, Output: output, GitCache: use}, nil
}

func (d *Docker) createGolden(ctx context.Context, key, volume string) error {
	labels := append([]string{"--label", labelProduct + "=" + d.cfg.Prefix, "--label", labelWarm + "=" + key}, d.extraLabels()...)
	_, err := d.run(ctx, append(append([]string{"volume", "create"}, labels...), volume)...)
	return err
}

// setBox is a running Box whose setup worked, of the adapter d, on the checkout from at commit. data is its Docker
// volume, empty for a Box that wrote into the golden volume itself.
type setBox struct {
	d      *Docker
	key    Key
	name   string
	commit string
	from   Checkout
	data   string
}

// saveBox stops the Box and saves it as the state of key, into a golden volume that exists. The keys it removes first
// the Box makes again as it starts.
func (d *Docker) saveBox(ctx context.Context, b setBox, key string) (domain.WarmState, error) {
	image, volume := d.warmNames(key)
	ws := domain.WarmState{Key: key, Image: image, Volume: volume, BuiltAt: time.Now().UTC().Truncate(time.Second), Commit: b.commit}
	active, err := activeSnapshots(ctx, b.name)
	if err != nil {
		return ws, err
	}
	record, err := d.setupRecord(ctx, b.name, b.from.Dir)
	if err != nil {
		return ws, err
	}
	if _, err := boxScript(ctx, b.name, forgetScript); err != nil {
		return ws, fmt.Errorf("remove the Box's keys: %w", err)
	}
	if _, err := d.run(ctx, "stop", "-t", "30", b.name); err != nil {
		return ws, err
	}
	if err := b.copyData(ctx, volume); err != nil {
		return ws, err
	}
	if err := b.d.keepIgnored(ctx, b.key, b.from, b.name, b.commit, volume); err != nil {
		return ws, err
	}
	names, err := d.ownEnv(ctx, b.name)
	if err != nil {
		return ws, err
	}
	args := []string{"commit"}
	for _, name := range names {
		args = append(args, "--change", "ENV "+name+"=")
	}
	for k, v := range map[string]string{
		labelProduct: d.cfg.Prefix, labelWarm: ws.Key, labelWarmCommit: ws.Commit, labelWarmBuilt: ws.BuiltAt.Format(time.RFC3339), labelWarmActive: active,
		labelWarmSetup: record,
	} {
		args = append(args, "--change", labelChange(k, v))
	}
	if _, err := d.run(ctx, append(args, b.name, image)...); err != nil {
		return ws, err
	}
	ws.ImageBytes = d.imageBytes(ctx, image)
	return ws, nil
}

// labelChange is the commit change that sets the label k to v as it is. The change is a Dockerfile LABEL, which expands
// $name and ${name:-default} even in double quotes, so each $ is escaped: a setup line's $HOME stays in the record.
func labelChange(k, v string) string {
	return "LABEL " + k + "=" + strings.ReplaceAll(strconv.Quote(v), "$", `\$`)
}

// prepare starts the build Box and runs the checkout, the patches and the setup line in it. It gives the Box's name,
// the commit checked out, the tail of the setup output and how the checkout used the mirror owner names, if any.
func (d *Docker) prepare(ctx context.Context, b WarmBuild, volume string, owner *Docker) (box, commit, output string, use domain.GitCacheUse, err error) {
	key := Key{Task: b.Task, Run: 1, Gen: 1}
	if err := d.Up(ctx, Spec{Key: key, Portal: b.Portal, BoxToken: b.BoxToken, Images: b.Images, BoxEnv: b.BoxEnv, golden: volume}); err != nil {
		return "", "", "", use, fmt.Errorf("start the build Box: %w", err)
	}
	if use, err = d.checkoutBuild(ctx, key, b, owner); err != nil {
		return "", "", "", use, fmt.Errorf("check out: %w", err)
	}
	box, tree := d.name(key.Task, string(Box)), domain.Tree(b.Checkout.Dir)
	for _, p := range b.Patches {
		if err := apply(ctx, box, tree, p); err != nil {
			return "", "", "", use, err
		}
	}
	if commit, err = d.run(ctx, "exec", "-u", BoxUID, box, "git", "-C", tree, "rev-parse", "HEAD"); err != nil {
		return "", "", "", use, err
	}
	if b.Setup != "" {
		if output, err = setupKeeping(ctx, workTree{box, b.Checkout.Dir}, b.Setup, buildKeep, buildBytes, nil); err != nil {
			return "", "", "", use, fmt.Errorf("set up with %s: %w", b.Setup, err)
		}
	}
	return box, strings.TrimSpace(commit), domain.OutputTail(output), use, nil
}

// checkoutBuild fills a named mirror, then checks out through it in a reader, so the build Box never mounts it.
func (d *Docker) checkoutBuild(ctx context.Context, key Key, b WarmBuild, owner *Docker) (domain.GitCacheUse, error) {
	var use domain.GitCacheUse
	if repo := b.Checkout.Mirror; repo.Host != "" {
		var err error
		if use, err = d.fillFor(ctx, GitFill{Key: key, Images: b.Images, Repo: repo, URL: b.Checkout.URL, Limits: b.GitCache, Wait: b.GitCacheWait}, owner); err != nil {
			return use, err
		}
		lim := use.CheckoutLimits("", b.Checkout.Commit, b.GitCache)
		c, volume := b.Checkout, ""
		c.MirrorBound = lim.CheckoutBound
		if use.Used() {
			volume = domain.MirrorVolume(owner.cfg.Prefix, BoxUID, repo)
		}
		co, err := d.readerCheckout(ctx, key, b.Images, c, volume)
		if err != nil {
			return use, err
		}
		use = use.Checked(co.Mirror, lim)
	}
	_, err := d.Checkout(ctx, key.Task, domain.MainBox, b.Checkout)
	return use, err
}

func (d *Docker) readyWarm(ctx context.Context, key, image, volume string) (domain.WarmState, bool) {
	got, err := d.inspect(ctx, "image", []string{image})
	if err != nil || len(got) != 1 || got[0].Config.Labels[labelWarm] != key {
		return domain.WarmState{}, false
	}
	if _, err := d.run(ctx, "volume", "inspect", "--format", "{{.Name}}", volume); err != nil {
		return domain.WarmState{}, false
	}
	l := got[0].Config.Labels
	built, _ := time.Parse(time.RFC3339, l[labelWarmBuilt])
	return domain.WarmState{Key: key, Image: image, Volume: volume, BuiltAt: built, Commit: l[labelWarmCommit], ImageBytes: d.imageBytes(ctx, image)}, true
}

// builder is the adapter of warm builds. Its prefix keeps a build's Box out of the tasks List finds.
func (d *Docker) builder() *Docker {
	return &Docker{cfg: Config{Prefix: d.cfg.Prefix + "-wb", Images: d.cfg.Images, Labels: d.cfg.Labels}, flights: map[string]*flight{}, told: map[string]bool{}}
}

// clear removes every container, network and volume of this adapter's prefix: for the builder, what a build left. It
// gives what it removed as "kind name".
func (d *Docker) clear(ctx context.Context) ([]string, error) {
	of := "label=" + labelProduct + "=" + d.cfg.Prefix
	var removed []string
	var errs []error
	for _, kind := range []string{"container", "network", "volume"} {
		ls := []string{kind, "ls", "--filter", of, "--format", "{{.Name}}"}
		if kind == "container" {
			ls = []string{"ps", "-a", "--filter", of, "--format", "{{.Names}}"}
		}
		names, err := d.lines(ctx, ls...)
		if err == nil {
			err = d.remove(ctx, kind, names)
		}
		for _, n := range names {
			removed = append(removed, kind+" "+n)
		}
		errs = append(errs, err)
	}
	return removed, errors.Join(errs...)
}

func apply(ctx context.Context, box, tree string, p Patch) error {
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", "-u", BoxUID, "-w", tree, box, "git", "apply")
	cmd.Stdin, cmd.Stderr = strings.NewReader(p.Diff), &errOut
	if err := cmd.Run(); err != nil {
		if msg := lastLines(errOut.String(), 5); msg != "" {
			return fmt.Errorf("apply %s: %s", p.Name, msg)
		}
		return fmt.Errorf("apply %s: %w", p.Name, err)
	}
	return nil
}

// haveWarm checks the warm state a Box would start from is on this machine. It is never pulled: it was built here.
func (d *Docker) haveWarm(ctx context.Context, w *domain.WarmState) error {
	if w == nil {
		return nil
	}
	if _, err := d.run(ctx, "image", "inspect", "--format", "{{.Id}}", w.Image); err != nil {
		return fmt.Errorf("docker: the warm state %s is not on this machine: %w", w.Key, err)
	}
	if w.Volume == "" {
		return nil
	}
	if _, err := d.run(ctx, "volume", "inspect", "--format", "{{.Name}}", w.Volume); err != nil {
		return fmt.Errorf("docker: the warm state %s has no golden volume on this machine: %w", w.Key, err)
	}
	return nil
}

// goldenScript copies the golden volume once per Box volume. Its marker, written last, keeps what that Box's Docker wrote.
// It serves only states saved with no labelWarmActive. PickWarm drops those once the Box image changes, so the first
// release after one that both lists active snapshots and has a new Box image can remove it and copyGolden.
const goldenScript = `[ -e /to/.moor-golden ] || { cp -a /from/. /to/ && touch /to/.moor-golden; }`

func (d *Docker) copyGolden(ctx context.Context, l layout) error {
	w := l.spec.Warm
	if w == nil || w.Volume == "" {
		return nil
	}
	return d.fill(ctx, l, w.Volume+":/from:ro", goldenScript)
}

func (d *Docker) fill(ctx context.Context, l layout, from, script string, args ...string) error {
	k := l.spec.Key
	name := d.name(k.Task, "golden")
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return err
	}
	run := append([]string{"run", "--rm", "--name", name}, d.labels(k, "golden")...)
	run = append(run, "--network", "none", "--user", "root", "--entrypoint", "bash",
		"-v", from, "-v", d.name(k.Task, boxVolume(volBoxDocker, l.spec.box()))+":/to", l.spec.Images.Box, "-c", script, "bash")
	if _, err := d.run(ctx, append(run, args...)...); err != nil {
		return fmt.Errorf("docker: fill the Box's Docker data from %s: %w", from, err)
	}
	return nil
}
