package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/testimpact"
	"github.com/IniZio/moor/internal/testimpact/gotest"
)

type named struct {
	name string
	m    *testimpact.Map
}

func loadMaps(spec string) ([]named, error) {
	var out []named
	for _, kv := range strings.Split(spec, ",") {
		name, p, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, fmt.Errorf("-maps wants name=file,name=file, got %q", kv)
		}
		m, err := testimpact.Read(p)
		if err != nil {
			return nil, fmt.Errorf("read map: %w", err)
		}
		out = append(out, named{name, m})
	}
	return out, nil
}

type tally struct {
	block, scope []float64
	all          int
	reasons      map[string]int
}

// replayCmd replays merged pull requests against maps and prints how many of each package's tests the selection keeps, by changed lines and by whole function.
func replayCmd(args []string) error {
	fl := flag.NewFlagSet("replay", flag.ContinueOnError)
	root := fl.String("root", ".", "repository root")
	maps := fl.String("maps", "", "name=file,name=file")
	n := fl.Int("n", 40, "merged pull requests to replay")
	rev := fl.String("rev", "origin/develop", "history to take them from")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	ms, err := loadMaps(*maps)
	if err != nil {
		return err
	}
	out, err := gitOut(*root, "log", "--first-parent", "--merges", "--format=%H %s", "-n", strconv.Itoa(*n), *rev)
	if err != nil {
		return err
	}
	tallies := map[string]*tally{}
	for _, nm := range ms {
		tallies[nm.name] = &tally{reasons: map[string]int{}}
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		sha, subj, _ := strings.Cut(l, " ")
		if err := replayOne(*root, sha, subj, ms, tallies); err != nil {
			fmt.Fprintf(os.Stderr, "skip %.9s: %v\n", sha, err)
		}
	}
	return summarize(ms, tallies)
}

func touches(root, sha, dir string) (bool, error) {
	out, err := gitOut(root, "diff", "--name-only", sha+"^1", sha)
	if err != nil {
		return false, err
	}
	for _, f := range strings.Fields(out) {
		if path.Dir(f) == dir {
			return true, nil
		}
	}
	return false, nil
}

func replayOne(root, sha, subj string, ms []named, tallies map[string]*tally) error {
	fmt.Printf("%.9s %.58s", sha, subj)
	for _, nm := range ms {
		hit, err := touches(root, sha, nm.m.Dir)
		if err != nil || !hit {
			fmt.Printf(" | %s -", nm.name)
			continue
		}
		ch, err := gotest.Classify(root, nm.m, sha+"^1", sha)
		if err != nil {
			return fmt.Errorf("classify: %w", err)
		}
		b := nm.m.Select(ch, testimpact.Options{})
		s := nm.m.Select(ch, testimpact.Options{ByScope: true})
		t := tallies[nm.name]
		t.block, t.scope = append(t.block, share(b)), append(t.scope, share(s))
		if b.All {
			t.all++
			t.reasons[b.Reason]++
		}
		fmt.Printf(" | %s block %d scope %d of %d", nm.name, b.Count(), s.Count(), b.Total)
	}
	fmt.Println()
	return nil
}

func share(s testimpact.Selection) float64 {
	if s.Total == 0 {
		return 0
	}
	return float64(s.Count()) / float64(s.Total)
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64{}, xs...)
	sort.Float64s(s)
	return s[len(s)/2]
}

func mean(xs []float64) float64 {
	t := 0.0
	for _, x := range xs {
		t += x
	}
	if len(xs) == 0 {
		return 0
	}
	return t / float64(len(xs))
}

func summarize(ms []named, tallies map[string]*tally) error {
	fmt.Println("share of a package's tests selected, over the pull requests that changed a file of the package itself")
	for _, nm := range ms {
		t := tallies[nm.name]
		fmt.Printf("%-8s prs %2d  by lines: median %3.0f%% mean %3.0f%%   by function: median %3.0f%% mean %3.0f%%   whole package fallbacks %d\n",
			nm.name, len(t.block), 100*median(t.block), 100*mean(t.block), 100*median(t.scope), 100*mean(t.scope), t.all)
		for r, c := range t.reasons {
			fmt.Printf("           %2d x %.110s\n", c, r)
		}
	}
	return nil
}

// mutantsCmd lists functions to mutate: random ones that at least one test of the map runs.
func mutantsCmd(args []string) error {
	fl := flag.NewFlagSet("mutants", flag.ContinueOnError)
	mp := fl.String("map", "", "map file")
	n := fl.Int("n", 20, "how many")
	seed := fl.Int64("seed", 1, "random seed")
	decls := fl.Bool("decls", false, "pick package-level constants and variables, run or not, instead of covered functions")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	m, err := testimpact.Read(*mp)
	if err != nil {
		return fmt.Errorf("read map: %w", err)
	}
	cov := m.ScopeCoverage()
	var pool []int
	for s, sc := range m.Scopes {
		if mutable(m.Files[sc.File], sc, cov[s], *decls) {
			pool = append(pool, s)
		}
	}
	rand.New(rand.NewSource(*seed)).Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	for i := 0; i < *n && i < len(pool); i++ {
		sc := m.Scopes[pool[i]]
		fmt.Printf("%s\t%s\t%d\t%d\n", m.Files[sc.File], sc.Key, i, cov[pool[i]])
	}
	return nil
}

func mutable(file string, sc testimpact.Scope, covered int, decls bool) bool {
	if strings.HasSuffix(file, "_templ.go") || strings.HasSuffix(file, "_test.go") {
		return false
	}
	isDecl := sc.Kind == "decl" && (strings.HasPrefix(sc.Key, "const:") || strings.HasPrefix(sc.Key, "var:"))
	if decls {
		return isDecl
	}
	return covered > 0 && sc.Kind == "func"
}

func mutateCmd(args []string) error {
	fl := flag.NewFlagSet("mutate", flag.ContinueOnError)
	file := fl.String("file", "", "Go file")
	key := fl.String("key", "", "scope key, such as Server.handle or var:x")
	op := fl.Int("op", 0, "which mutation to try first")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	desc, err := gotest.Mutate(*file, *key, *op)
	if err != nil {
		return fmt.Errorf("mutate: %w", err)
	}
	fmt.Println(desc)
	return nil
}
