package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/domain"
)

// start is a task start's git part as the runner's readerCheckout does it: fill, then the reader checkout through the
// mirror with the bound the fill allows, then the fill's outcome checked against what the checkout measured.
func (b *bench) start(name string, repo domain.Repo, st step, run int) (sample, error) {
	ctx := context.Background()
	b.tasks++
	key := docker.Key{Task: domain.TaskID("b" + strconv.Itoa(b.tasks)), Run: 1, Gen: 1}
	defer func() { _ = b.d.Down(ctx, docker.Key{Task: key.Task, Run: 99, Gen: 99}) }()
	s := sample{Repo: name, Step: st.Name, Run: run, Slow: st.Slow}
	up := time.Now()
	if err := b.d.Up(ctx, docker.Spec{Key: key, Portal: b.portal, BoxToken: "box.t", DeskToken: "desk.t", NoBox: true}); err != nil {
		return s, fmt.Errorf("up: %w", err)
	}
	s.UpSeconds = time.Since(up).Seconds()
	c, err := b.checkout(name, repo, st)
	if err != nil {
		return s, err
	}
	off, err := logSize(b.logPath)
	if err != nil {
		return s, err
	}
	began := time.Now()
	use, lim := domain.GitCacheUse{}, domain.DefaultGitCacheLimits()
	if st.Cache {
		if use, lim, err = b.fill(ctx, key, repo, &c); err != nil {
			return s, err
		}
	}
	filled := time.Now()
	s.FillSeconds = filled.Sub(began).Seconds()
	s.FillBytes, s.Requests, off = b.sent(off, repo)
	co, err := b.d.ReaderCheckout(ctx, key, docker.Images{}, c)
	if err != nil {
		return s, fmt.Errorf("checkout: %w", err)
	}
	s.CheckoutSeconds, s.WallSeconds = time.Since(filled).Seconds(), time.Since(began).Seconds()
	bytes, reqs, _ := b.sent(off, repo)
	s.CheckoutBytes, s.Requests = bytes, s.Requests+reqs
	s.CheckoutFetchedBytes = co.Mirror.FetchedBytes
	if st.Cache {
		use = use.Checked(co.Mirror, lim)
		s.State, s.Reason = string(use.State()), use.Reason()
		f := use.Facts()
		s.ReportedFillBytes, s.MirrorBytes, s.MirrorPacks = f.FillBytes, f.SizeBytes, f.Packs
	} else {
		s.State = "no cache"
	}
	return s, nil
}

// checkout is what the step checks out: the default branch, or the pull request's head as the runner names it.
func (b *bench) checkout(name string, repo domain.Repo, st step) (docker.Checkout, error) {
	host := b.fast
	if st.Slow {
		host = b.slow
	}
	c := docker.Checkout{URL: "http://" + host + "/" + string(repo.Path) + ".git", Host: host}
	if !st.PR {
		return c, nil
	}
	out, err := exec.Command("git", "-C", b.bare(name), "rev-parse", prRef).Output()
	if err != nil {
		return c, fmt.Errorf("the pull request's head: %w", err)
	}
	c.Ref, c.Commit = prRef, strings.TrimSpace(string(out))
	return c, nil
}

func (b *bench) fill(ctx context.Context, key docker.Key, repo domain.Repo, c *docker.Checkout) (domain.GitCacheUse, domain.GitCacheLimits, error) {
	lim := domain.DefaultGitCacheLimits()
	use, err := b.d.FillGitCache(ctx, docker.GitFill{Key: key, Repo: repo, URL: c.URL, Limits: lim})
	if err != nil {
		return use, lim, fmt.Errorf("fill: %w", err)
	}
	lim = use.CheckoutLimits(c.Ref, c.Commit, lim)
	if use.Used() {
		c.Mirror, c.MirrorBound = repo, lim.CheckoutBound
	}
	return use, lim, nil
}

func logSize(path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("the forge's log: %w", err)
	}
	return st.Size(), nil
}

// sent sums $bytes_sent over the forge's log lines for the repository written since off, and gives the new offset.
func (b *bench) sent(off int64, repo domain.Repo) (int64, int, int64) {
	time.Sleep(300 * time.Millisecond)
	f, err := os.Open(b.logPath)
	if err != nil {
		return -1, 0, off
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(off, 0); err != nil {
		return -1, 0, off
	}
	var bytes int64
	n, read := 0, off
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		read += int64(len(line)) + 1
		fields := strings.Fields(line)
		if len(fields) < 5 || !strings.HasPrefix(fields[2], "/"+string(repo.Path)+".git/") {
			continue
		}
		v, _ := strconv.ParseInt(fields[4], 10, 64)
		bytes += v
		n++
	}
	return bytes, n, read
}

// copyIn times a plain copy of the mirror's packs to a fresh volume, the copy-in step of a checkout on its own.
func (b *bench) copyIn(repo domain.Repo) int64 {
	vol := domain.MirrorVolume(b.prefix, docker.DefaultBoxUID, repo)
	out, err := exec.Command("docker", "run", "--rm", "--name", b.prefix+"-copyin", "--network", "none", "--user", "root",
		"-v", vol+":/m:ro", "-v", "/t", "--entrypoint", "sh", b.box, "-c",
		"sync; a=$(date +%s%N); cp /m/objects/pack/pack-* /t/ && sync; b=$(date +%s%N); echo $(( (b - a) / 1000000 ))").Output()
	if err != nil {
		return -1
	}
	ms, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return ms
}

// servePortal answers the proxies' policy reads as the portal would for a task on example-org/medium that may also
// read the other generated repositories, over either forge port.
func (b *bench) servePortal(gw string) (func(), error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		return nil, fmt.Errorf("listen for the portal: %w", err)
	}
	var allowed []any
	for _, r := range repos {
		allowed = append(allowed, map[string]any{"host": "github.com", "path": org + "/" + r.Name})
	}
	registry := map[string]any{"name": "registry", "hosts": []string{"registry.npmjs.org"}, "allow": []string{"*"}}
	git := map[string]any{"name": "git", "hosts": []string{b.slow, b.fast}, "allow": []string{
		"GET /{repo}.git/info/refs", "POST /{repo}.git/git-upload-pack", "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack",
	}}
	policies := map[string]any{
		"Bearer box.t": map[string]any{
			"version": 1, "repo": map[string]any{"host": "github.com", "path": org + "/medium"},
			"allowed": allowed, "rules": []any{registry, git},
		},
		"Bearer desk.t": map[string]any{"version": 1, "rules": []any{registry}},
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := policies[r.Header.Get("Authorization")]
		switch {
		case !ok:
			http.Error(w, "no", http.StatusUnauthorized)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/policy/"):
			_ = json.NewEncoder(w).Encode(p)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "portal:", err)
		}
	}()
	b.portal = "http://" + ln.Addr().String()
	return func() { _ = srv.Close() }, nil
}
