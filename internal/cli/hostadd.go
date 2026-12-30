package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/hostcheck"
	"github.com/IniZio/moor/internal/runnerrelease"
	"github.com/IniZio/moor/internal/wire"
)

const hostUsage = `       moor host add TARGET [--name N] [--slots N] [--yes]   join a Linux host you reach with ssh TARGET`

const remoteRunner = "~/.local/bin/moor-runner"

// linkLooks is how many seconds the portal gets to hear from a runner the join started.
const linkLooks = 30

// logCommand is the line of the join's output that reads the runner's log.
var logCommand = regexp.MustCompile(`journalctl --user -u \S+`)

// linkSleep waits between the looks at whether the portal has heard from a started runner; tests swap it so they do not sleep.
var linkSleep = func(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

var (
	releaseKey = runnerrelease.Key
	isTerminal = func(r io.Reader) bool {
		f, ok := r.(*os.File)
		if !ok {
			return false
		}
		info, err := f.Stat()
		return err == nil && info.Mode()&os.ModeCharDevice != 0
	}
)

type hostAdd struct {
	target, name string
	slots        int
	yes          bool
	env          Env
}

func host(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 || args[0] != "add" {
		return errors.New("usage: " + strings.TrimSpace(hostUsage))
	}
	h := hostAdd{env: env}
	fs := flag.NewFlagSet("host add", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	fs.StringVar(&h.name, "name", "", "the host's name in moor; its own name when left out")
	fs.IntVar(&h.slots, "slots", 0, "tasks the host runs at once to start with; one when left out. It is changed on the Hosts page afterwards")
	fs.BoolVar(&h.yes, "yes", false, "make the changes without asking")
	var targets []string
	for rest := args[1:]; ; rest = fs.Args()[1:] {
		if err := fs.Parse(rest); err != nil {
			return fmt.Errorf("host add: %w", err)
		}
		if fs.NArg() == 0 {
			break
		}
		targets = append(targets, fs.Arg(0))
	}
	if len(targets) != 1 || h.slots < 0 {
		return errors.New("usage: " + strings.TrimSpace(hostUsage))
	}
	h.target = targets[0]
	s, err := env.load()
	if err != nil {
		return err
	}
	return h.run(ctx, s)
}

// run reads the host, fetches and checks the runner on this laptop, asks once, then puts the runner on the host, checks
// the host with it, joins it and starts its service. Only the join takes a token, so a stop before it leaves no machine.
func (h hostAdd) run(ctx context.Context, s session) error {
	uname, err := h.ssh(ctx, "uname -snm", nil)
	if err != nil {
		return err
	}
	goos, node, goarch, err := system(uname)
	if err != nil {
		return err
	}
	h.name = cmp(h.name, node)
	var w wire.Update
	if err := s.fetch(ctx, http.MethodGet, "/api/runner/release?"+url.Values{"os": {goos}, "arch": {goarch}}.Encode(), nil, &w); err != nil {
		return fmt.Errorf("the runner for %s/%s: %w; run the command from Add a host on the host instead", goos, goarch, err)
	}
	bin, err := fetchRunner(ctx, w, goos, goarch)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(bin) }()
	if err := h.ask(s.Portal, w.Build); err != nil {
		return err
	}
	f, err := os.Open(bin)
	if err != nil {
		return fmt.Errorf("the runner: %w", err)
	}
	defer func() { _ = f.Close() }()
	if _, err := h.ssh(ctx, "mkdir -p ~/.local/bin && cat > "+remoteRunner+".new && chmod 755 "+remoteRunner+".new && mv "+remoteRunner+".new "+remoteRunner, f); err != nil {
		return err
	}
	facts, err := h.check(ctx)
	if err != nil {
		return err
	}
	return h.join(ctx, s, facts)
}

func (h hostAdd) check(ctx context.Context) (hostcheck.Facts, error) {
	var facts hostcheck.Facts
	out, err := h.ssh(ctx, remoteRunner+" check -json", nil)
	if err != nil {
		return facts, err
	}
	if err := json.Unmarshal([]byte(out), &facts); err != nil {
		return facts, fmt.Errorf("read the check: %w", err)
	}
	if err := facts.Print(h.env.Out); err != nil {
		return facts, err //nolint:wrapcheck // the output's own words
	}
	switch {
	case len(facts.Stopping()) > 0:
		return facts, fmt.Errorf("%s cannot run a task without %s: not joined", h.target, strings.Join(facts.Stopping(), ", "))
	case !facts.UserManager:
		return facts, fmt.Errorf("%s has no systemd user manager, so a runner started over ssh would end with the session: not joined", h.target)
	}
	return facts, nil
}

func (h hostAdd) join(ctx context.Context, s session, facts hostcheck.Facts) error {
	var added struct {
		Host struct {
			ID string `json:"id"`
		} `json:"host"`
		JoinCommand string `json:"join_command"`
	}
	if err := s.fetch(ctx, http.MethodPost, "/api/hosts", nil, &added, http.StatusCreated); err != nil {
		return fmt.Errorf("add the host: %w", err)
	}
	cmd, ok := strings.CutPrefix(added.JoinCommand, runnerrelease.Binary+" join ")
	if !ok {
		return fmt.Errorf("the portal's join command %q does not start with %s join", added.JoinCommand, runnerrelease.Binary)
	}
	cmd = remoteRunner + " join " + cmd + " -name " + quote(h.name)
	if h.slots > 0 {
		cmd += " -slots " + strconv.Itoa(h.slots)
	}
	out, err := h.ssh(ctx, cmd, nil)
	if err != nil {
		return err
	}
	_, _ = io.WriteString(h.env.Out, out+"\n")
	if err := h.waitLinked(ctx, s, added.Host.ID, logCommand.FindString(out)); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(h.env.Out, "%s is linked. %s\n", h.name, facts.Summary())
	return nil
}

// waitLinked asks the portal about the machine once a second for linkLooks seconds, so "linked" is what the portal says
// and not that the join returned. logs is the command the join printed for reading the runner's log.
func (h hostAdd) waitLinked(ctx context.Context, s session, id, logs string) error {
	for look := 0; ; look++ {
		linked, err := h.linked(ctx, s, id)
		if err != nil || linked {
			return err
		}
		if look == linkLooks {
			return h.neverLinked(logs)
		}
		if err := linkSleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

func (h hostAdd) neverLinked(logs string) error {
	err := fmt.Errorf("%s: the runner started but the portal has not heard from it for %d s", h.target, linkLooks)
	if logs == "" {
		return err
	}
	return fmt.Errorf("%w; read its log on the host with %s", err, logs)
}

// linked is whether the portal's list of machines, as the Machines page reads it, has the machine linked.
func (h hostAdd) linked(ctx context.Context, s session, id string) (bool, error) {
	var list struct {
		Hosts []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"hosts"`
	}
	if err := s.fetch(ctx, http.MethodGet, "/api/hosts", nil, &list); err != nil {
		return false, fmt.Errorf("ask the portal whether %s is linked: %w", h.name, err)
	}
	for _, m := range list.Hosts {
		if m.ID == id {
			return m.State == "linked", nil
		}
	}
	return false, nil
}

// ask lists the changes and asks once. Without a terminal to answer, --yes is the answer.
func (h hostAdd) ask(portal, build string) error {
	_, _ = fmt.Fprintf(h.env.Out, "Changes on %s, none as root:\n  put moor-runner %s in ~/.local/bin\n  join %s as %s\n  start the runner as a systemd user service\n", h.target, build, portal, h.name)
	switch {
	case h.yes:
		return nil
	case !isTerminal(h.env.In):
		return errors.New("no terminal to ask in: run again with --yes to make these changes; nothing changed")
	}
	_, _ = io.WriteString(h.env.Out, "Go ahead? [y/N] ")
	var answer string
	_, _ = fmt.Fscanln(h.env.In, &answer)
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return errors.New("not added: nothing changed")
	}
	return nil
}

// ssh runs cmd on the target with the system ssh, so the person's own config, jump hosts and agent apply. BatchMode
// makes ssh fail where it would ask.
func (h hostAdd) ssh(ctx context.Context, cmd string, in io.Reader) (string, error) {
	_, _ = fmt.Fprintf(h.env.Out, "%s$ %s\n", h.target, cmd)
	c := exec.CommandContext(ctx, "ssh", "-o", "BatchMode=yes", h.target, cmd)
	var stdout, stderr bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = in, &stdout, &stderr
	err := c.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 255:
		return "", fmt.Errorf("%s\nrun `ssh %s` once in your terminal, then try again", strings.TrimSpace(stderr.String()), h.target)
	case err != nil:
		return "", fmt.Errorf("on %s, %s failed: %w: %s", h.target, cmd, err, strings.TrimSpace(stderr.String()+stdout.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// system is the release names of the host's system and processor type, and its own name, from uname -snm.
func system(uname string) (goos, node, goarch string, err error) {
	f := strings.Fields(uname)
	if len(f) != 3 || f[0] != "Linux" {
		return "", "", "", fmt.Errorf("the host says it is %q: moor runs on Linux hosts", uname)
	}
	switch f[2] {
	case "x86_64", "amd64":
		return "linux", f[1], "amd64", nil
	case "aarch64", "arm64":
		return "linux", f[1], "arm64", nil
	}
	return "", "", "", fmt.Errorf("the host's processor is %s: moor publishes runners for x86_64 and aarch64", f[2])
}

// fetchRunner downloads the release on this laptop and checks it as the runner's self-update does, so the host is
// sent only a binary the release key signed. It is a file the caller removes.
func fetchRunner(ctx context.Context, w wire.Update, goos, goarch string) (string, error) {
	key, err := releaseKey()
	if err != nil {
		return "", err
	}
	if err := runnerrelease.Admit(key, w, goos, goarch); err != nil {
		return "", err //nolint:wrapcheck // the check's own words
	}
	tgz, err := download(ctx, w.URL)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tgz) }()
	sum, err := runnerrelease.SHA256Of(tgz)
	if err != nil {
		return "", err //nolint:wrapcheck // the check's own words
	}
	if sum != w.SHA256 {
		return "", fmt.Errorf("the tarball of build %s has sha256 %s, not %s", w.Build, sum, w.SHA256)
	}
	return runnerrelease.Unpack(tgz, func(r io.Reader) (string, error) { return tempFile(r) }) //nolint:wrapcheck // the unpack's own words
}

func download(ctx context.Context, from string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s", from, resp.Status)
	}
	return tempFile(resp.Body)
}

func tempFile(r io.Reader) (string, error) {
	f, err := os.CreateTemp("", "."+runnerrelease.Binary+"-*")
	if err != nil {
		return "", fmt.Errorf("a temporary file: %w", err)
	}
	_, err = io.Copy(f, r)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write %s: %w", filepath.Base(f.Name()), err)
	}
	return f.Name(), nil
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// quote is s as one word to the host's shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
