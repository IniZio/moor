// Command gitcache-bench drives the Docker adapter's git cache the way the runner's task start does, against a
// throttled nginx forge, and writes each run's wall time and the bytes the forge's log says it sent.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/domain"
)

const (
	rate     = 102400
	org      = "example-org"
	behindBy = 50
)

type repoSpec struct {
	Name  string
	New   []string
	Shape []string
	Steps []step
	PR    bool
}

type step struct {
	Name  string
	Cache bool
	Slow  bool
	PR    bool
}

var (
	coldFast = step{"cold", false, false, false}
	fillFast = step{"first-fill", true, false, false}
	hitSlow  = step{"hit", true, true, false}
	coldSlow = step{"cold", false, true, false}
	fillSlow = step{"first-fill", true, true, false}
	// prSteps check out a pull request's head 100 commits behind main that changes 200 files and adds 100.
	prSteps = []step{fillFast, {"pr-head", true, false, true}, {"pr-head", true, true, true}, {"pr-cold", false, false, true}}
)

const prRef = "refs/pull/1/head"

var repos = []repoSpec{
	{Name: "small", New: []string{"40", "3", "10", "20", "44"}, Shape: []string{"2", "20", "1000", "4000"}, Steps: []step{coldSlow, fillSlow, hitSlow}},
	{Name: "medium", New: []string{"250", "6", "200", "500", "43"}, Steps: []step{coldFast, fillFast, hitSlow}},
	{Name: "large", New: []string{"6000", "6", "200", "500", "42"}, Steps: []step{coldFast, fillFast, hitSlow}},
}

type sample struct {
	Repo, Step                   string
	Run                          int
	Slow                         bool
	State, Reason                string
	UpSeconds                    float64
	FillSeconds, CheckoutSeconds float64
	WallSeconds                  float64
	FillBytes, CheckoutBytes     int64
	Requests                     int
	ReportedFillBytes            int64
	MirrorBytes                  int64
	MirrorPacks                  int
	CheckoutFetchedBytes         int64
	CopyInMillis                 int64 `json:",omitempty"`
}

type result struct {
	Rate     int
	FullPack map[string]int64
	Samples  []sample
}

type bench struct {
	d          *docker.Docker
	box        string
	prefix     string
	src        string
	gen        string
	logPath    string
	slow, fast string
	portal     string
	tasks      int
	out        result
}

func main() {
	b := &bench{out: result{Rate: rate, FullPack: map[string]int64{}}}
	var gw, tag, outPath, only string
	var allSlow, pr bool
	runs := 3
	flag.StringVar(&gw, "gw", "", "the Docker bridge gateway, where the forge and the fake portal listen")
	flag.StringVar(&b.slow, "slow", "", "host:port of the forge at 100 KB/s")
	flag.StringVar(&b.fast, "fast", "", "host:port of the unthrottled forge")
	flag.StringVar(&b.logPath, "log", "", "the forge's access log")
	flag.StringVar(&b.src, "src", "", "the directory the forge serves")
	flag.StringVar(&b.gen, "gen", "", "genrepo.py")
	flag.StringVar(&tag, "tag", "dev", "the moor-fresh-* image tag")
	flag.StringVar(&b.prefix, "prefix", "gcbench", "the adapter's container prefix")
	flag.StringVar(&outPath, "out", "results.json", "where the samples go")
	flag.StringVar(&only, "only", "", "comma-separated repositories to run, all when empty")
	flag.IntVar(&runs, "runs", runs, "runs of each step")
	flag.BoolVar(&allSlow, "all-slow", false, "run every step at 100 KB/s, the cold and first-fill ones too")
	flag.BoolVar(&pr, "pr", false, "run only the pull request steps")
	flag.Parse()
	if pr {
		for i := range repos {
			repos[i].Steps, repos[i].PR = prSteps, true
		}
	}
	if allSlow {
		for i := range repos {
			for j := range repos[i].Steps {
				repos[i].Steps[j].Slow = true
			}
		}
	}
	err := b.run(gw, tag, outPath, only, runs)
	fmt.Print(table(b.out), "\n", gates(b.out))
	if err != nil {
		log.Fatal(err)
	}
}

func (b *bench) run(gw, tag, outPath, only string, runs int) error {
	im := docker.Images{Box: "moor-fresh-box:" + tag, Desk: "moor-fresh-desk:" + tag, Relay: "moor-fresh-relay:" + tag, Proxy: "moor-fresh-proxy:" + tag}
	d, err := docker.New(docker.Config{Prefix: b.prefix, Images: im})
	if err != nil {
		return fmt.Errorf("the adapter: %w", err)
	}
	b.d, b.box = d, im.Box
	stop, err := b.servePortal(gw)
	if err != nil {
		return err
	}
	defer stop()
	for _, r := range repos {
		if only != "" && !strings.Contains(","+only+",", ","+r.Name+",") {
			continue
		}
		if err := b.repo(r, runs); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		if err := b.save(outPath); err != nil {
			return err
		}
	}
	return nil
}

func (b *bench) save(path string) error {
	data, err := json.MarshalIndent(b.out, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the results: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write the results: %w", err)
	}
	return nil
}

func (b *bench) repo(r repoSpec, runs int) error {
	repo := domain.Repo{Host: "github.com", Path: domain.RepoPath(org + "/" + r.Name)}
	defer func() { _, _ = b.d.RemoveGitCache(context.Background(), []domain.Repo{repo}) }()
	if err := b.generate(r); err != nil {
		return err
	}
	if r.PR {
		if err := b.pullRequest(r); err != nil {
			return err
		}
	}
	for run := 1; run <= runs; run++ {
		if err := b.fresh(r, repo, run); err != nil {
			return err
		}
	}
	if r.PR {
		return nil
	}
	return b.behind(r, repo, runs)
}

func (b *bench) behind(r repoSpec, repo domain.Repo, runs int) error {
	for run := 1; run <= runs; run++ {
		if err := b.more(r, run); err != nil {
			return err
		}
		s, err := b.start(r.Name, repo, step{"behind-50", true, true, false}, run)
		if err != nil {
			return err
		}
		b.record(s)
	}
	return nil
}

// fresh runs the repository's steps from no mirror.
func (b *bench) fresh(r repoSpec, repo domain.Repo, run int) error {
	if _, err := b.d.RemoveGitCache(context.Background(), []domain.Repo{repo}); err != nil {
		return fmt.Errorf("drop the mirror: %w", err)
	}
	for _, st := range r.Steps {
		s, err := b.start(r.Name, repo, st, run)
		if err != nil {
			return err
		}
		if st.Name == "first-fill" {
			s.CopyInMillis = b.copyIn(repo)
		}
		b.record(s)
	}
	return nil
}

func (b *bench) record(s sample) {
	log.Printf("%s %s #%d slow=%v: %s wall %.2f s (fill %.2f, checkout %.2f), forge sent %d + %d bytes in %d requests, mirror %d bytes",
		s.Repo, s.Step, s.Run, s.Slow, s.State, s.WallSeconds, s.FillSeconds, s.CheckoutSeconds, s.FillBytes, s.CheckoutBytes, s.Requests, s.MirrorBytes)
	b.out.Samples = append(b.out.Samples, s)
}

func (b *bench) bare(name string) string { return filepath.Join(b.src, org, name+".git") }

// generate makes the served repository once and packs it as a forge would, then records its full pack.
func (b *bench) generate(r repoSpec) error {
	bare := b.bare(r.Name)
	if _, err := os.Stat(filepath.Join(bare, "moor-bench-ready")); err != nil {
		_ = os.RemoveAll(bare)
		args := append(append([]string{"-I", b.gen, "new"}, r.New...), r.Shape...)
		script := "git init -q --bare \"$1\" && git -C \"$1\" symbolic-ref HEAD refs/heads/main && shift && python3 \"$@\" | git -C \"$BARE\" fast-import --done --quiet && git -C \"$BARE\" -c pack.threads=2 gc -q && touch \"$BARE/moor-bench-ready\""
		cmd := exec.Command("sh", append([]string{"-c", script, "sh", bare}, args...)...)
		cmd.Env, cmd.Stderr = append(os.Environ(), "BARE="+bare), os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("generate %s: %w", r.Name, err)
		}
	}
	packs, _ := filepath.Glob(filepath.Join(bare, "objects", "pack", "*.pack"))
	var n int64
	for _, p := range packs {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	b.out.FullPack[r.Name] = n
	return nil
}

// pullRequest puts the pull request's head on prRef once.
func (b *bench) pullRequest(r repoSpec) error {
	if exec.Command("git", "-C", b.bare(r.Name), "rev-parse", "-q", "--verify", prRef).Run() == nil {
		return nil
	}
	args := append([]string{"-I", b.gen, "pr", "100", "200", "100", "7"}, r.Shape...)
	cmd := exec.Command("sh", append([]string{"-c", "python3 \"$@\" | git -C \"$BARE\" fast-import --done --quiet", "sh"}, args...)...)
	cmd.Env, cmd.Stderr = append(os.Environ(), "BARE="+b.bare(r.Name)), os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("make the pull request: %w", err)
	}
	return nil
}

// more puts behindBy commits on the served main, so the mirror is that many behind.
func (b *bench) more(r repoSpec, run int) error {
	args := append([]string{"-I", b.gen, "more", strconv.Itoa(behindBy), "6", strconv.Itoa(1000 + run)}, r.Shape...)
	cmd := exec.Command("sh", append([]string{"-c", "python3 \"$@\" | git -C \"$BARE\" fast-import --done --quiet", "sh"}, args...)...)
	cmd.Env, cmd.Stderr = append(os.Environ(), "BARE="+b.bare(r.Name)), os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("push %d commits: %w", behindBy, err)
	}
	return nil
}
