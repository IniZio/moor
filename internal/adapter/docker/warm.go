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
	d.warming.Lock()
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

func (d *Docker) build(ctx context.Context, bd *Docker, b WarmBuild, image, volume string) (WarmBuilt, error) {
	labels := []string{"--label", labelProduct + "=" + d.cfg.Prefix, "--label", labelWarm + "=" + b.Key}
	if _, err := d.run(ctx, append(append([]string{"volume", "create"}, labels...), volume)...); err != nil {
		return WarmBuilt{}, err
	}
	box, commit, output, use, err := bd.prepare(ctx, b, volume, d)
	if err != nil {
		return WarmBuilt{}, err
	}
	if _, err := d.run(ctx, "stop", "-t", "30", box); err != nil {
		return WarmBuilt{}, err
	}
	ws := domain.WarmState{Key: b.Key, Image: image, Volume: volume, BuiltAt: time.Now().UTC().Truncate(time.Second), Commit: commit}
	args := []string{"commit"}
	for _, name := range runtimeEnv {
		args = append(args, "--change", "ENV "+name+"=")
	}
	for k, v := range map[string]string{labelProduct: d.cfg.Prefix, labelWarm: ws.Key, labelWarmCommit: ws.Commit, labelWarmBuilt: ws.BuiltAt.Format(time.RFC3339)} {
		args = append(args, "--change", "LABEL "+k+"="+strconv.Quote(v))
	}
	if _, err := d.run(ctx, append(args, box, image)...); err != nil {
		return WarmBuilt{}, err
	}
	ws.ImageBytes = d.imageBytes(ctx, image)
	return WarmBuilt{State: ws, Output: output, GitCache: use}, nil
}

// prepare starts the build Box and runs the checkout, the patches and the setup line in it. It gives the Box's name,
// the commit checked out, the tail of the setup output and how the checkout used the mirror owner names, if any.
func (d *Docker) prepare(ctx context.Context, b WarmBuild, volume string, owner *Docker) (box, commit, output string, use domain.GitCacheUse, err error) {
	key := Key{Task: b.Task, Run: 1, Gen: 1}
	if err := d.Up(ctx, Spec{Key: key, Portal: b.Portal, BoxToken: b.BoxToken, Images: b.Images, golden: volume}); err != nil {
		return "", "", "", use, fmt.Errorf("start the build Box: %w", err)
	}
	if use, err = d.checkoutBuild(ctx, key, b, owner); err != nil {
		return "", "", "", use, fmt.Errorf("check out: %w", err)
	}
	box = d.name(key.Task, string(Box))
	for _, p := range b.Patches {
		if err := apply(ctx, box, p); err != nil {
			return "", "", "", use, err
		}
	}
	if commit, err = d.run(ctx, "exec", "-u", "1000", box, "git", "-C", "/workspace", "rev-parse", "HEAD"); err != nil {
		return "", "", "", use, err
	}
	if b.Setup != "" {
		if output, err = setupKeeping(ctx, box, b.Setup, buildKeep, buildBytes, nil); err != nil {
			return "", "", "", use, fmt.Errorf("set up with %s: %w", b.Setup, err)
		}
	}
	return box, strings.TrimSpace(commit), domain.OutputTail(output), use, nil
}

// checkoutBuild checks the build's repository out. With a mirror named it fills the mirror first, then checks out in a
// reader container through it, so the build Box itself never mounts the mirror and its checkout finds the reader's marker.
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
			volume = domain.MirrorVolume(owner.cfg.Prefix, repo)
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
	return &Docker{cfg: Config{Prefix: d.cfg.Prefix + "-wb", Images: d.cfg.Images}, flights: map[string]*flight{}, repos: map[string]bool{}}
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

func apply(ctx context.Context, box string, p Patch) error {
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", "-u", "1000", "-w", "/workspace", box, "git", "apply")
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
const goldenScript = `[ -e /to/.moor-golden ] || { cp -a /from/. /to/ && touch /to/.moor-golden; }`

func (d *Docker) copyGolden(ctx context.Context, l layout) error {
	w, k := l.spec.Warm, l.spec.Key
	if w == nil || w.Volume == "" {
		return nil
	}
	name := d.name(k.Task, "golden")
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return err
	}
	args := append([]string{"run", "--rm", "--name", name}, d.labels(k, "golden")...)
	args = append(args, "--network", "none", "--user", "root", "--entrypoint", "sh",
		"-v", w.Volume+":/from:ro", "-v", d.name(k.Task, boxVolume(volBoxDocker, l.spec.box()))+":/to", l.spec.Images.Box, "-c", goldenScript)
	if _, err := d.run(ctx, args...); err != nil {
		return fmt.Errorf("docker: copy the golden volume of the warm state %s: %w", w.Key, err)
	}
	return nil
}
