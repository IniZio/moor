package main

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/testimpact"
	"github.com/IniZio/moor/internal/testimpact/gotest"
)

func collectCmd(args []string) error {
	fl := flag.NewFlagSet("collect", flag.ContinueOnError)
	root := fl.String("root", ".", "repository root")
	target := fl.String("target", "", "package whose tests the map is of, such as ./cmd/portal")
	out := fl.String("out", "", "file to write")
	jobs := fl.Int("j", 0, "tests to run at once, default one per processor")
	limit := fl.Int("limit", 0, "keep only the first n tests, for trying the tool")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	if *target == "" || *out == "" {
		return fmt.Errorf("collect needs -target and -out")
	}
	start := time.Now()
	m, err := gotest.Collect(gotest.CollectOptions{Root: *root, Target: *target, Jobs: *jobs, Limit: *limit, Log: os.Stderr})
	if err != nil {
		return fmt.Errorf("collect %s: %w", *target, err)
	}
	if err := m.Write(*out); err != nil {
		return fmt.Errorf("write %s: %w", *out, err)
	}
	fmt.Printf("%s: %d tests, %d regions, %d scopes, build %.0f s, run %.0f s, %.0f s in all\n", *target, len(m.Tests), m.Regions.Len(), len(m.Scopes), m.BuildSec, m.CollectSec, time.Since(start).Seconds())
	return nil
}

// regexOf matches exactly the named top-level tests, for go test -run.
func regexOf(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return "^(" + strings.Join(q, "|") + ")$"
}

// selectCmd prints the first line "some N TOTAL" or "all TOTAL REASON" and, after "some", a second line with the go test -run pattern.
func selectCmd(args []string) error {
	fl := flag.NewFlagSet("select", flag.ContinueOnError)
	root := fl.String("root", ".", "repository root")
	mp := fl.String("map", "", "map file")
	from := fl.String("from", "", "revision the diff starts at, default the commit the map was built at")
	to := fl.String("to", "", "revision the diff ends at, default the working tree")
	byScope := fl.Bool("by-scope", false, "select by whole function, not by changed lines")
	explain := fl.Bool("explain", false, "print the changes that select the most tests")
	list := fl.Bool("list", false, "print one test name per line after the first line")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	m, err := testimpact.Read(*mp)
	if err != nil {
		return fmt.Errorf("read map: %w", err)
	}
	if *from == "" {
		*from = m.Commit
	}
	ch, err := gotest.Classify(*root, m, *from, *to)
	if err != nil {
		return fmt.Errorf("classify the change: %w", err)
	}
	sel := m.Select(ch, testimpact.Options{ByScope: *byScope, Explain: *explain})
	if sel.All {
		fmt.Printf("all %d %s\n", sel.Total, sel.Reason)
		return nil
	}
	fmt.Printf("some %d %d\n", len(sel.Run), sel.Total)
	for _, w := range sel.Why {
		fmt.Fprintln(os.Stderr, w)
	}
	if *list {
		fmt.Println(strings.Join(sel.Run, "\n"))
		return nil
	}
	fmt.Println(regexOf(sel.Run))
	return nil
}

func infoCmd(args []string) error {
	fl := flag.NewFlagSet("info", flag.ContinueOnError)
	mp := fl.String("map", "", "map file")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	m, err := testimpact.Read(*mp)
	if err != nil {
		return fmt.Errorf("read map: %w", err)
	}
	bad := 0
	for _, t := range m.Tests {
		if t.Status != testimpact.StatusPass {
			bad++
		}
	}
	fmt.Printf("commit %s target %s tests %d (not passing %d) files %d regions %d scopes %d names %d build %.0f s run %.0f s\n",
		m.Commit, m.Target, len(m.Tests), bad, len(m.Files), m.Regions.Len(), len(m.Scopes), len(m.Names), m.BuildSec, m.CollectSec)
	return nil
}
