package main

import (
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/wire"
)

type config struct {
	listen         string
	database       string
	userHeader     string
	orgName        string
	homeDir        string
	home           homeConfig
	publicURL      string
	notifyEvery    time.Duration
	pushClient     *http.Client
	internalURL    string
	internalSecret string
	linkTick       time.Duration
	// keepWindow is how long a done or failed task keeps its containers, so a person can reopen or look.
	keepWindow time.Duration
	// sessionSweepEvery spaces the sweeps of saved sessions, hourly when zero.
	sessionSweepEvery time.Duration
	// keepEnded is how many ended tasks a machine keeps the containers of; past it, those that ended earliest go.
	keepEnded int
	// cpuFloor is the fewest free processors a machine's host has when it takes a new task; zero holds none for processors.
	cpuFloor     int
	cpuFloorText string
	linkTickText string
	// swapFloor is the whole GiB of swap a machine's host keeps free while Boxes sleep on it; zero stops no sleeping Box for swap.
	swapFloor     int
	swapFloorText string
	prepareTasks  bool
	// timeLimit is how long a task may run before it fails.
	timeLimit time.Duration
	// askExpiry is how long a task an event started waits on its agent's ask before it ends unanswered.
	askExpiry time.Duration
	// stuckLimit is how long a task an event started waits at a terminal prompt nobody can be told of before it fails.
	stuckLimit time.Duration
	// runnerArgs is what the join command carries after its own flags. Its image flags name the task images to the portal
	// and never reach the join line, as every task start names the images.
	runnerArgs string
	// runnerReleaseURL is where runner releases live, each under v<version>. Empty sends runners no update.
	runnerReleaseURL string
	// build is this portal's own build, the one each runner is updated to.
	build          string
	images         wire.Images
	trustedOrigins []string
	secretKey      []byte
	// databaseSchema holds the portal's tables when the database is shared, and seedSettingsFile its first settings.
	databaseSchema   string
	seedSettingsFile string
	// askLimits, streamPoll and boxWait are set short by tests that would wait one out; zero keeps the product's.
	askLimits  askLimits
	streamPoll time.Duration
	boxWait    time.Duration
	// dbMaxConns caps the database pool when the database url names no pool_max_conns.
	dbMaxConns     int32
	dbMaxConnsText string
	signIn         signInConfig
	gitCache       domain.GitCacheLimits
	gitCacheText   gitCacheFlags
	// blobs is where results' files go, from PORTAL_BLOBS_*; blobStore is the store it names, or domain.NoBlobs.
	blobs     blobs.Config
	blobStore domain.BlobStore
}

const usage = `portal [flags]

Each flag has an environment variable. PORTAL_SECRET_KEY has no flag: it is the base64 of a 32-byte key.
PORTAL_INTERNAL_SECRET has no flag either: every replica gets the same one, and with -internal-url it
lets a terminal hop to the replica that holds a machine's link.

PORTAL_BLOBS_ENDPOINT, _BUCKET, _ACCESS_KEY and _SECRET_KEY, with _REGION and _PREFIX, name an S3-compatible bucket for
results' files. They have no flags. With none set the portal has no blob store.

The GitHub App, its private key and its webhook secret are a github_app credential in the settings document.`

// parseConfig reads flags, each defaulting to its environment variable. The user header has no default,
// because which header the sign-in proxy sets is the operator's to say.
func parseConfig(args []string, getenv func(string) string) (config, error) {
	var c config
	var origins, keep, keepEnded, limit, expiry, stuck string
	var err error
	fs := flag.NewFlagSet("portal", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.listen, "listen", orDefault(getenv("PORTAL_LISTEN"), "127.0.0.1:8080"), "address to listen on (PORTAL_LISTEN)")
	fs.StringVar(&c.database, "database-url", getenv("PORTAL_DATABASE_URL"), "Postgres URL (PORTAL_DATABASE_URL)")
	fs.StringVar(&c.userHeader, "user-header", getenv("PORTAL_USER_HEADER"), "request header that carries the signed-in person (PORTAL_USER_HEADER)")
	fs.StringVar(&c.homeDir, "home-dir", getenv("PORTAL_HOME_DIR"), "folder holding the checked-out organisation home, whose skills/ folders are the organisation skills and whose tasks/*.yaml are imported once as saved task specs (PORTAL_HOME_DIR)")
	fs.StringVar(&c.publicURL, "public-url", getenv("PORTAL_PUBLIC_URL"), "address runners reach the portal at, such as https://portal.example.com (PORTAL_PUBLIC_URL); without it no host can join or link")
	fs.StringVar(&c.internalURL, "internal-url", getenv("PORTAL_INTERNAL_URL"), "address other portal replicas reach this one at, such as http://10.0.0.5:8080 (PORTAL_INTERNAL_URL); without it no terminal hops here")
	fs.StringVar(&c.orgName, "org-name", getenv("PORTAL_ORG_NAME"), "organisation name shown on Settings (PORTAL_ORG_NAME)")
	fs.StringVar(&origins, "trusted-origins", getenv("PORTAL_TRUSTED_ORIGINS"), "comma-separated origins allowed to post when the proxy rewrites the host (PORTAL_TRUSTED_ORIGINS)")
	fs.StringVar(&keep, "keep-window", orDefault(getenv("PORTAL_KEEP_WINDOW"), defaultKeepWindow), "how long a done or failed task keeps its containers, such as 24h (PORTAL_KEEP_WINDOW)")
	fs.StringVar(&keepEnded, "keep-ended", orDefault(getenv("PORTAL_KEEP_ENDED"), strconv.Itoa(machine.DefaultKeepEnded)), "how many ended tasks each host keeps the containers of, the earliest ended going first past it (PORTAL_KEEP_ENDED)")
	c.bindRunners(fs, getenv)
	c.bindStorage(fs, getenv)
	fs.StringVar(&limit, "time-limit", orDefault(getenv("PORTAL_TIME_LIMIT"), defaultTimeLimit), "how long a task may run before it fails, such as 4h (PORTAL_TIME_LIMIT)")
	fs.StringVar(&stuck, "stuck-limit", orDefault(getenv("PORTAL_STUCK_LIMIT"), "15m"), "how long a task an event started waits at a terminal prompt nobody watching can answer before it fails, such as 15m (PORTAL_STUCK_LIMIT)")
	fs.StringVar(&expiry, "ask-expiry", orDefault(getenv("PORTAL_ASK_EXPIRY"), "24h"), "how long a task an event started waits for an answer to its agent's ask, such as 24h (PORTAL_ASK_EXPIRY)")
	c.home.bind(fs, getenv)
	c.signIn.bind(fs, getenv)
	c.gitCacheText.bind(fs, getenv)
	if err := fs.Parse(args); err != nil {
		return config{}, fmt.Errorf("%w\n%s", err, usage)
	}
	if err = c.readHostLimits(keepEnded); err != nil {
		return config{}, err
	}
	if err = c.readOperations(keep, limit, expiry, stuck); err != nil {
		return config{}, err
	}
	if err = c.checkStorage(); err != nil {
		return config{}, err
	}
	if err = c.checkHome(); err != nil {
		return config{}, err
	}
	c.trustedOrigins = splitList(origins)
	c.build = version
	if err = c.readSecrets(getenv); err != nil {
		return config{}, err
	}
	if err = c.checkRequired(); err != nil {
		return config{}, err
	}
	return c, nil
}

// readHostLimits reads what the operator sets about a host's load: how many ended tasks a machine keeps, how many
// processors it must have free to take a new task, and how much swap it keeps free while Boxes sleep on it.
func (c *config) readHostLimits(keepEnded string) error {
	var err error
	if c.keepEnded, err = strconv.Atoi(keepEnded); err != nil || c.keepEnded <= 0 {
		return fmt.Errorf("keep-ended must be a whole number above zero, such as %d", machine.DefaultKeepEnded)
	}
	if c.cpuFloor, err = strconv.Atoi(c.cpuFloorText); err != nil || c.cpuFloor < 0 {
		return fmt.Errorf("cpu-floor must be a whole number, zero or more, such as %d", machine.DefaultCPUFloor)
	}
	if c.swapFloor, err = strconv.Atoi(c.swapFloorText); err != nil || c.swapFloor < 0 {
		return fmt.Errorf("swap-floor must be a whole number of GiB, zero or more, such as %d", machine.DefaultSwapFloor>>30)
	}
	return c.readLinkTick()
}

// readLinkTick reads how often the portal settles each runner link; empty leaves it to the controller's own default.
func (c *config) readLinkTick() (err error) {
	if c.linkTickText != "" {
		c.linkTick, err = positive("link-tick", c.linkTickText, "250ms")
	}
	return err
}

func (c config) swapFloorBytes() *uint64 {
	b := uint64(c.swapFloor) << 30
	return &b
}

func (c *config) bindRunners(fs *flag.FlagSet, getenv func(string) string) {
	fs.StringVar(&c.cpuFloorText, "cpu-floor", orDefault(getenv("PORTAL_CPU_FLOOR"), strconv.Itoa(machine.DefaultCPUFloor)), "how many processors a host's host must have free to take a new task, a queued task waiting otherwise; 0 holds none for processors (PORTAL_CPU_FLOOR)")
	fs.StringVar(&c.swapFloorText, "swap-floor", orDefault(getenv("PORTAL_SWAP_FLOOR"), strconv.Itoa(machine.DefaultSwapFloor>>30)), "how many GiB of swap a host's host keeps free while Boxes sleep on it, the Boxes that slept longest stopping under it; 0 stops none for swap (PORTAL_SWAP_FLOOR)")
	fs.StringVar(&c.linkTickText, "link-tick", getenv("PORTAL_LINK_TICK"), "how often the portal settles each runner link and offers it waiting tasks, such as 250ms; empty takes 2s (PORTAL_LINK_TICK)")
	fs.StringVar(&c.runnerArgs, "runner-args", getenv("PORTAL_RUNNER_ARGS"), "flags the join command ends with, such as -clone-url; its -box-image, -desk-image, -relay-image and -proxy-image name the images of every task start and never appear on the join line (PORTAL_RUNNER_ARGS)")
	fs.StringVar(&c.runnerReleaseURL, "runner-release-url", getenv("PORTAL_RUNNER_RELEASE_URL"), "where runner releases live, such as https://github.com/example-org/moor/releases/download, each release under v<version> (PORTAL_RUNNER_RELEASE_URL); without it no runner updates itself")
	fs.BoolVar(&c.prepareTasks, "prepare-tasks", getenv("PORTAL_PREPARE_TASKS") == "true", "prepare a repository by a task whose agent sees setup run, not by a background build (PORTAL_PREPARE_TASKS=true); every runner must serve warm.save")
}

// readSecrets reads what only the environment gives: the key that seals stored secrets, the secret replicas share, and
// the blob store, whose keys are secrets too.
func (c *config) readSecrets(getenv func(string) string) error {
	key, err := base64.StdEncoding.DecodeString(getenv("PORTAL_SECRET_KEY"))
	if err != nil || len(key) != secretbox.KeySize {
		return errors.New("PORTAL_SECRET_KEY must be the base64 of a 32-byte key")
	}
	c.secretKey = key
	c.internalSecret = getenv("PORTAL_INTERNAL_SECRET")
	return c.readBlobs(getenv)
}

// splitList reads a comma-separated list, dropping blanks.
func splitList(text string) []string {
	var out []string
	for _, o := range strings.Split(text, ",") {
		if o = strings.TrimSpace(o); o != "" {
			out = append(out, o)
		}
	}
	return out
}

// defaultKeepWindow is a day: long enough to reopen a task the next morning, short enough that a host
// does not fill with the containers of finished tasks. The spec leaves the length open.
const defaultKeepWindow = "24h"

// defaultTimeLimit is four hours: room for an evidence run that builds and drives an app, short enough that a stuck
// session frees its machine the same working day. The spec fixes a limit but not its length.
const defaultTimeLimit = "4h"

// positive reads the duration flag name, which must be above zero.
func positive(name, text, example string) (time.Duration, error) {
	d, err := time.ParseDuration(text)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a duration above zero, such as %s", name, example)
	}
	return d, nil
}

// readOperations reads what the operator sets about running tasks and machines: the keep window, the time limit, the
// ask expiry, the stuck limit and the runner args, which must stay one line because a person pastes the join command
// into a shell.
func (c *config) readOperations(keep, limit, expiry, stuck string) error {
	var err error
	if c.keepWindow, err = positive("keep-window", keep, "24h"); err != nil {
		return err
	}
	if c.timeLimit, err = positive("time-limit", limit, "4h"); err != nil {
		return err
	}
	if c.askExpiry, err = positive("ask-expiry", expiry, "24h"); err != nil {
		return err
	}
	if c.stuckLimit, err = positive("stuck-limit", stuck, "15m"); err != nil {
		return err
	}
	if c.gitCache, err = c.gitCacheText.limits(); err != nil {
		return err
	}
	if strings.ContainsAny(c.runnerArgs, "\r\n") {
		return errors.New("runner-args must be on one line")
	}
	c.images = runnerImages(c.runnerArgs)
	if u, err := url.Parse(c.runnerReleaseURL); c.runnerReleaseURL != "" && (err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http")) {
		return errors.New("runner-release-url must be an http or https address, such as https://github.com/example-org/moor/releases/download")
	}
	c.runnerReleaseURL = strings.TrimSuffix(c.runnerReleaseURL, "/")
	return nil
}

// runnerImages reads the image flags out of the join line's args, so they stay the operator's one place for images.
func runnerImages(args string) wire.Images {
	var im wire.Images
	slot := map[string]*string{"box-image": &im.Box, "desk-image": &im.Desk, "relay-image": &im.Relay, "proxy-image": &im.Proxy}
	words := strings.Fields(args)
	for i, w := range words {
		name, val, inline := strings.Cut(strings.TrimLeft(w, "-"), "=")
		p, ok := slot[name]
		switch {
		case !ok || !strings.HasPrefix(w, "-"):
		case inline:
			*p = val
		case i+1 < len(words):
			*p = words[i+1]
		}
	}
	return im
}

// joinArgs is args without the four image flags, in the -f v, -f=v and --f=v forms, as the join line names no image.
func joinArgs(args string) string {
	words := strings.Fields(args)
	keep := words[:0:0]
	for i := 0; i < len(words); i++ {
		w := words[i]
		name, _, inline := strings.Cut(strings.TrimLeft(w, "-"), "=")
		if !strings.HasPrefix(w, "-") || !slices.Contains(imageFlags, name) {
			keep = append(keep, w)
		} else if !inline && i+1 < len(words) {
			i++
		}
	}
	return strings.Join(keep, " ")
}

var imageFlags = []string{"box-image", "desk-image", "relay-image", "proxy-image"}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
