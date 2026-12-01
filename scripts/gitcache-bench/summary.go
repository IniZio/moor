package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// gates are acceptance tests 1, 2, 3 and 17 of the git cache plan.
const (
	hitSeconds    = 30
	hitBytes      = 300_000
	fillOverCold  = 0.05
	mirrorOfCold  = 0.10
	smallAddedSec = 2
)

func pick(ss []sample, repo, step string) []sample {
	var out []sample
	for _, s := range ss {
		if s.Repo == repo && s.Step == step {
			out = append(out, s)
		}
	}
	return out
}

func median(ss []sample, f func(sample) float64) float64 {
	if len(ss) == 0 {
		return math.NaN()
	}
	v := make([]float64, len(ss))
	for i, s := range ss {
		v[i] = f(s)
	}
	slices.Sort(v)
	if len(v)%2 == 1 {
		return v[len(v)/2]
	}
	return (v[len(v)/2-1] + v[len(v)/2]) / 2
}

func span(ss []sample, f func(sample) float64) string {
	var v []string
	for _, s := range ss {
		x := f(s)
		if x >= 1000 {
			v = append(v, fmt.Sprintf("%.0f", x))
		} else {
			v = append(v, fmt.Sprintf("%.2f", x))
		}
	}
	return strings.Join(v, " / ")
}

func total(s sample) float64 { return float64(s.FillBytes + s.CheckoutBytes) }
func wall(s sample) float64  { return s.WallSeconds }

// writeTable prints one row per repository and step: the three runs, then the median.
func table(r result) string {
	var w strings.Builder
	w.WriteString("| repository | step | forge | state | wall s (runs) | wall s median | bytes sent (runs) | median MB | at 100 KB/s s | mirror MB | copy-in ms |\n")
	w.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, spec := range repos {
		for _, step := range []string{"cold", "first-fill", "hit", "behind-50"} {
			ss := pick(r.Samples, spec.Name, step)
			if len(ss) == 0 {
				continue
			}
			forge := "unthrottled"
			if ss[0].Slow {
				forge = "100 KB/s"
			}
			mb := median(ss, total) / 1e6
			fmt.Fprintf(&w, "| %s | %s | %s | %s | %s | %.2f | %s | %.3f | %.1f | %.1f | %s |\n", spec.Name, step, forge, ss[0].State,
				span(ss, wall), median(ss, wall), span(ss, total), mb, median(ss, total)/rate,
				median(ss, func(s sample) float64 { return float64(s.MirrorBytes) })/1e6, span(ss, func(s sample) float64 { return float64(s.CopyInMillis) }))
		}
	}
	return w.String()
}

func verdict(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

// writeGates judges each gate on every run, not the median, so one bad run fails it.
func gates(r result) string {
	var w strings.Builder
	for _, repo := range []string{"medium", "large"} {
		repoGates(&w, r, repo)
	}
	smallGate(&w, r)
	return w.String()
}

func repoGates(w *strings.Builder, r result, repo string) {
	hits := pick(r.Samples, repo, "hit")
	if len(hits) == 0 {
		return
	}
	ok := true
	for _, s := range hits {
		ok = ok && s.WallSeconds < hitSeconds && total(s) < hitBytes && s.State == "hit"
	}
	fmt.Fprintf(w, "- test 1 (%s): second start at 100 KB/s, wall %s s, sent %s bytes; want under %d s and %d bytes: %s\n",
		repo, span(hits, wall), span(hits, total), hitSeconds, hitBytes, verdict(ok))
	colds, fills := pick(r.Samples, repo, "cold"), pick(r.Samples, repo, "first-fill")
	ok = len(colds) > 0 && len(colds) == len(fills)
	var ratios []string
	for i := range min(len(colds), len(fills)) {
		d := float64(fills[i].FillBytes)/float64(colds[i].CheckoutBytes) - 1
		ratios = append(ratios, fmt.Sprintf("%+.2f%%", 100*d))
		ok = ok && math.Abs(d) <= fillOverCold
	}
	fmt.Fprintf(w, "- test 2 (%s): first fill bytes against the cold checkout's, per run %s; want within 5%%: %s\n", repo, strings.Join(ratios, " / "), verdict(ok))
	mirror, cold := median(fills, func(s sample) float64 { return float64(s.MirrorBytes) }), median(colds, func(s sample) float64 { return float64(s.CheckoutBytes) })
	fmt.Fprintf(w, "- test 3 (%s): mirror %.1f MB against a cold checkout's %.1f MB, %.3f (full pack %.1f MB); want within %.0f%%: %s\n",
		repo, mirror/1e6, cold/1e6, mirror/cold, float64(r.FullPack[repo])/1e6, 100*mirrorOfCold, verdict(math.Abs(mirror/cold-1) <= mirrorOfCold))
}

func smallGate(w *strings.Builder, r result) {
	cold, hit, fill := pick(r.Samples, "small", "cold"), pick(r.Samples, "small", "hit"), pick(r.Samples, "small", "first-fill")
	if len(hit) == 0 {
		return
	}
	added, addedFill := median(hit, wall)-median(cold, wall), median(fill, wall)-median(cold, wall)
	fmt.Fprintf(w, "- test 17 (small): a hit start adds %+.2f s, a first-fill start %+.2f s, against a start with no cache (medians at 100 KB/s); want under %d s: %s\n",
		added, addedFill, smallAddedSec, verdict(added < smallAddedSec && addedFill < smallAddedSec))
}
