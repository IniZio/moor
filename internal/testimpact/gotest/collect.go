package gotest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/testimpact"
)

// CollectOptions say what to build the map of.
type CollectOptions struct {
	// Root is the repository root and Target the package whose tests the map is of, such as ./cmd/portal.
	Root, Target string
	// Jobs is how many tests run at once. Zero means one per processor.
	Jobs int
	// Limit, when positive, keeps only the first tests, for trying the tool.
	Limit int
	// Timeout is how long one test may run.
	Timeout time.Duration
	Log     io.Writer
}

type pkgInfo struct {
	ImportPath     string
	Dir            string
	Standard       bool
	ForTest        string
	GoFiles        []string
	CgoFiles       []string
	TestGoFiles    []string
	XTestGoFiles   []string
	IgnoredGoFiles []string
	Module         *struct{ Main bool }
}

type listing struct {
	module string
	pkgs   []pkgInfo
}

func goOut(root string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func goList(root, target string) (*listing, error) {
	mod, err := goOut(root, "go", "list", "-m")
	if err != nil {
		return nil, err
	}
	out, err := goOut(root, "go", "list", "-deps", "-test", "-json=ImportPath,Dir,Standard,ForTest,GoFiles,CgoFiles,TestGoFiles,XTestGoFiles,IgnoredGoFiles,Module", target)
	if err != nil {
		return nil, err
	}
	l := &listing{module: strings.TrimSpace(string(mod))}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p pkgInfo
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("read go list output: %w", err)
		}
		if p.Standard || p.Module == nil || !p.Module.Main || strings.HasSuffix(p.ImportPath, ".test") || strings.HasSuffix(p.ImportPath, "_test") {
			continue
		}
		l.pkgs = append(l.pkgs, p)
	}
	return l, nil
}

func basePath(importPath string) string {
	p, _, _ := strings.Cut(importPath, " [")
	return p
}

func rel(root, abs string) string {
	r, err := filepath.Rel(root, abs)
	if err != nil {
		return abs
	}
	return filepath.ToSlash(r)
}

// sources lists, per directory, the Go files that the map covers: every file the build compiled, and the test files of the target.
func (l *listing) sources(root, target string) (files []string, ignored []string, dirs []string, targetDir string) {
	seenDir := map[string]bool{}
	for _, p := range l.pkgs {
		d := rel(root, p.Dir)
		isTarget := "./"+d == target || d == strings.TrimPrefix(target, "./")
		if isTarget {
			targetDir = d
		}
		if !seenDir[d] {
			seenDir[d] = true
			dirs = append(dirs, d)
		}
		files = append(files, inDir(d, compiledNames(p, isTarget))...)
		ignored = append(ignored, inDir(d, p.IgnoredGoFiles)...)
	}
	sort.Strings(files)
	files = dedupe(files)
	sort.Strings(ignored)
	return files, dedupe(ignored), dirs, targetDir
}

func compiledNames(p pkgInfo, withTests bool) []string {
	names := append(append([]string{}, p.GoFiles...), p.CgoFiles...)
	if withTests {
		names = append(append(names, p.TestGoFiles...), p.XTestGoFiles...)
	}
	return names
}

func inDir(d string, names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, path.Join(d, n))
	}
	return out
}

func dedupe(s []string) []string {
	out := s[:0]
	for i, x := range s {
		if i == 0 || x != s[i-1] {
			out = append(out, x)
		}
	}
	return out
}

func (l *listing) coverPkgs() string {
	seen := map[string]bool{}
	var ps []string
	for _, p := range l.pkgs {
		if ip := basePath(p.ImportPath); !seen[ip] {
			seen[ip] = true
			ps = append(ps, ip)
		}
	}
	sort.Strings(ps)
	return strings.Join(ps, ",")
}

var skipLine = regexp.MustCompile(`(?m)^\s*--- SKIP: (\S+) `)

type runner struct {
	bin, dir, module string
	timeout          time.Duration
	tmp              string
	mu               sync.Mutex
	regionID         map[string]int
	regionFile       []string
	regionStart      []int
	regionEnd        []int
	covered          [][]int
	tests            []testimpact.Test
}

// Collect builds the test binary of the target with coverage on every package it depends on, runs each test of it alone, and returns the map.
func Collect(opt CollectOptions) (*testimpact.Map, error) {
	root, err := filepath.Abs(opt.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", opt.Root, err)
	}
	opt.Root = root
	l, err := goList(opt.Root, opt.Target)
	if err != nil {
		return nil, err
	}
	files, ignored, dirs, targetDir := l.sources(opt.Root, opt.Target)
	if targetDir == "" {
		return nil, fmt.Errorf("go list did not report %s", opt.Target)
	}
	tmp, err := os.MkdirTemp("", "testimpact-")
	if err != nil {
		return nil, fmt.Errorf("make a scratch folder: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	r := &runner{bin: filepath.Join(tmp, "target.test"), dir: filepath.Join(opt.Root, targetDir), module: l.module, timeout: opt.Timeout, tmp: tmp, regionID: map[string]int{}}
	if r.timeout == 0 {
		r.timeout = 10 * time.Minute
	}
	t0 := time.Now()
	build := exec.Command("go", "test", "-c", "-cover", "-covermode=set", "-coverpkg="+l.coverPkgs(), "-o", r.bin, opt.Target)
	build.Dir = opt.Root
	if out, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build the test binary: %w\n%s", err, out)
	}
	buildSec := time.Since(t0).Seconds()
	names, err := r.list(opt.Limit)
	if err != nil {
		return nil, err
	}
	t1 := time.Now()
	r.runAll(names, opt.Jobs, opt.Log)
	m := &testimpact.Map{
		Format: testimpact.Format, Target: opt.Target, Dir: targetDir, Dirs: dirs, Ignored: ignored,
		BuildSec: buildSec, CollectSec: time.Since(t1).Seconds(), Env: goEnv(opt.Root, l.module),
	}
	m.Commit = strings.TrimSpace(string(mustOut(opt.Root, "git", "rev-parse", "HEAD")))
	if err := fillScopes(m, opt.Root, files); err != nil {
		return nil, err
	}
	r.fill(m)
	return m, nil
}

func mustOut(root, name string, args ...string) []byte {
	out, _ := goOut(root, name, args...)
	return out
}

func goEnv(root, module string) map[string]string {
	env := map[string]string{"module": module}
	for _, k := range []string{"GOVERSION", "GOOS", "GOARCH"} {
		env[k] = strings.TrimSpace(string(mustOut(root, "go", "env", k)))
	}
	return env
}

func (r *runner) list(limit int) ([]string, error) {
	cmd := exec.Command(r.bin, "-test.list", "^(Test|Example|Fuzz)")
	cmd.Dir = r.dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list the tests: %w", err)
	}
	var names []string
	for _, l := range strings.Split(string(out), "\n") {
		if testName.MatchString(strings.TrimSpace(l)) {
			names = append(names, strings.TrimSpace(l))
		}
	}
	sort.Strings(names)
	if limit > 0 && len(names) > limit {
		names = names[:limit]
	}
	return names, nil
}

func (r *runner) runAll(names []string, jobs int, log io.Writer) {
	if jobs <= 0 {
		jobs = runtimeCPUs()
	}
	r.tests = make([]testimpact.Test, len(names))
	r.covered = make([][]int, len(names))
	ch := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < jobs; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range ch {
				r.runOne(i, names[i])
			}
		}()
	}
	for i := range names {
		ch <- i
	}
	close(ch)
	wg.Wait()
	if log != nil {
		_, _ = fmt.Fprintf(log, "ran %d tests\n", len(names))
	}
}

func (r *runner) runOne(i int, name string) {
	prof := filepath.Join(r.tmp, strconv.Itoa(i)+".out")
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.bin, "-test.run", "^"+regexp.QuoteMeta(name)+"$", "-test.count=1", "-test.v", "-test.coverprofile="+prof)
	cmd.Dir = r.dir
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	start := time.Now()
	err := cmd.Run()
	t := testimpact.Test{Name: name, Status: testimpact.StatusPass, Ms: int(time.Since(start).Milliseconds())}
	switch {
	case err != nil:
		t.Status = testimpact.StatusFail
	case skipLine.MatchString(buf.String()), !strings.Contains(buf.String(), "--- PASS: "+name+" "):
		t.Status = testimpact.StatusSkip
	}
	ran := r.readProfile(prof)
	_ = os.Remove(prof)
	r.mu.Lock()
	r.tests[i] = t
	r.covered[i] = ran
	r.mu.Unlock()
}

// readProfile returns the ids of the regions that ran, adding any region it has not seen to the table.
func (r *runner) readProfile(prof string) []int {
	data, err := os.ReadFile(prof)
	if err != nil {
		return nil
	}
	var ran []int
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range strings.Split(string(data), "\n") {
		loc, hit, ok := splitProfileLine(l)
		if !ok {
			continue
		}
		id, seen := r.regionID[loc]
		if !seen {
			id = r.addRegion(loc)
		}
		if hit && id >= 0 {
			ran = append(ran, id)
		}
	}
	return ran
}

// splitProfileLine reads "file:startLine.col,endLine.col statements count".
func splitProfileLine(l string) (loc string, hit, ok bool) {
	if l == "" || strings.HasPrefix(l, "mode:") {
		return "", false, false
	}
	i := strings.LastIndexByte(l, ' ')
	if i < 0 {
		return "", false, false
	}
	j := strings.LastIndexByte(l[:i], ' ')
	if j < 0 {
		return "", false, false
	}
	return l[:j], l[i+1:] != "0", true
}

func (r *runner) addRegion(loc string) int {
	colon := strings.LastIndexByte(loc, ':')
	startS, endS, found := strings.Cut(loc[colon+1:], ",")
	if colon < 0 || !found {
		r.regionID[loc] = -1
		return -1
	}
	s, _ := strconv.Atoi(strings.SplitN(startS, ".", 2)[0])
	e, _ := strconv.Atoi(strings.SplitN(endS, ".", 2)[0])
	id := len(r.regionFile)
	r.regionID[loc] = id
	r.regionFile = append(r.regionFile, strings.TrimPrefix(loc[:colon], r.module+"/"))
	r.regionStart = append(r.regionStart, s)
	r.regionEnd = append(r.regionEnd, e)
	return id
}
