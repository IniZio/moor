// Command runner runs tasks on a host and dials out to the portal.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

var version = "dev"

// harnessRE is a launcher's name, a file name in the desk image's launcher folder.
var harnessRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("runner", "err", err)
		os.Exit(1)
	}
}

// options are what a runner needs to serve a portal: where it dials, who it is, the key it proves it
// with, and the Docker objects it makes.
type options struct {
	portal, id, keyFile, prefix string
	images                      docker.Images
	slots                       int
	cloneURL                    string
	harness                     string
	keepImages                  bool
	gitFreeFloor                int64
}

// flags adds the options' flags to fs. portalHelp says what -portal means to the command.
func (o *options) flags(fs *flag.FlagSet, portalHelp string) {
	fs.StringVar(&o.portal, "portal", "", portalHelp)
	fs.StringVar(&o.id, "id", "", "this runner's id, as the portal enrolled it")
	fs.StringVar(&o.keyFile, "key", "", "file holding this runner's ed25519 seed, base64")
	fs.StringVar(&o.prefix, "prefix", "moor", "prefix of every Docker object the runner makes")
	fs.StringVar(&o.images.Box, "box-image", "", "Box image of a task whose start names none; the portal names it")
	fs.StringVar(&o.images.Desk, "desk-image", "", "desk image of a task whose start names none")
	fs.StringVar(&o.images.Relay, "relay-image", "", "relay image of a task whose start names none")
	fs.StringVar(&o.images.Proxy, "proxy-image", "", "proxy image of a task whose start names none")
	fs.IntVar(&o.slots, "slots", 1, "tasks this machine runs at once")
	fs.StringVar(&o.cloneURL, "clone-url", runner.DefaultCloneURL, "clone URL of a task's repository, {host} and {path} filled in")
	fs.BoolVar(&o.keepImages, "keep-old-images", false, "leave the task images of other releases on the machine instead of removing the ones no container uses")
	fs.StringVar(&o.harness, "harness", "", "launcher in the desk image that runs a task's session; empty takes the image's default")
	fs.Int64Var(&o.gitFreeFloor, "git-cache-free-floor", domain.DefaultGitCacheLimits().FreeFloor,
		"bytes of free disk under which a task start leaves its repository's git mirror as it is; 0 turns the check off")
}

func parse(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("runner", flag.ContinueOnError)
	o.flags(fs, "the portal's link URL, such as wss://portal.example.com/runner/link")
	if err := fs.Parse(args); err != nil {
		return o, fmt.Errorf("flags: %w", err)
	}
	if o.portal == "" || o.id == "" || o.keyFile == "" {
		return o, errors.New("-portal, -id and -key are required")
	}
	if err := checkSlots(o.slots); err != nil {
		return o, err
	}
	if o.harness != "" && !harnessRE.MatchString(o.harness) {
		return o, fmt.Errorf("-harness %q is not a launcher name: 1-32 of a-z 0-9 -", o.harness)
	}
	return o, nil
}

func checkSlots(n int) error {
	if n < 1 {
		return fmt.Errorf("-slots %d: a machine runs at least one task at once", n)
	}
	return nil
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) > 0 && args[0] == "join" {
		return join(ctx, args[1:], hostEnv())
	}
	if len(args) == 1 && args[0] == "version" {
		return say(os.Stdout, "%s\n", version)
	}
	o, err := parse(args)
	if err != nil {
		return err
	}
	return serve(ctx, o)
}

// serve links to the portal and runs its tasks until ctx ends. A runner the portal says is revoked has
// removed its tasks' containers by then, and ends without an error, so a service manager does not restart it.
func serve(ctx context.Context, o options) error {
	key, err := readKey(o.keyFile)
	if err != nil {
		return err
	}
	d, err := docker.New(docker.Config{Prefix: o.prefix, Images: o.images})
	if err != nil {
		return fmt.Errorf("docker: %w", err)
	}
	up, err := hostUpdater(version)
	if err != nil {
		return err
	}
	agent := link.AgentConfig{URL: o.portal, Runner: domain.RunnerID(o.id), Key: key, Build: version}
	var h runner.Host = host{d}
	if o.keepImages {
		h = keepingImages{host{d}}
	}
	cfg := o.config(agent, h, sessions{connect: host{d}.connect, attach: host{d}.attach, clear: host{d}.clear, argv: []string{"harness"}, harness: o.harness})
	err = runUpdating(ctx, cfg, up)
	switch {
	case errors.Is(err, runner.ErrRevoked):
		slog.Warn("this machine was revoked in the portal; its task containers are removed and the runner ends")
		return nil
	case errors.Is(err, runner.ErrUpdated), errors.Is(err, errRolledBack):
		return fmt.Errorf("%w; ending with an error so the service manager starts the binary now in place", err)
	case err != nil:
		return fmt.Errorf("run: %w", err)
	}
	return nil
}

// gitCacheWait bounds how long a start waits behind another start's fill of its mirror before it fetches on its own.
const gitCacheWait = 10 * time.Minute

// newRunner is where the adapters meet the runner.
func newRunner(agent link.AgentConfig, h runner.Host, s runner.Sessions, cloneURL string) *runner.Runner {
	return runner.New(runnerConfig(agent, h, s, cloneURL))
}

// config is the runner's config with the options' clone URL and slots.
func (o options) config(agent link.AgentConfig, h runner.Host, s runner.Sessions) runner.Config {
	cfg := runnerConfig(agent, h, s, o.cloneURL)
	cfg.Slots, cfg.Harness = o.slots, o.harness
	cfg.GitCache.Limits.FreeFloor = o.gitFreeFloor
	return cfg
}

func runnerConfig(agent link.AgentConfig, h runner.Host, s runner.Sessions, cloneURL string) runner.Config {
	return runner.Config{
		Dial: dialer(agent), Host: h, Sessions: s, CloneURL: cloneURL,
		Build: agent.Build, Machine: string(agent.Runner), Slots: 1, Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		GitCache: runner.GitCache{Limits: domain.DefaultGitCacheLimits(), Wait: gitCacheWait},
	}
}

func readKey(path string) (ed25519.PrivateKey, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 1<<10))
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("key: %s does not hold a base64 ed25519 seed", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
