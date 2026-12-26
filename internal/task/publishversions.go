package task

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// newVersion is version n of output that in makes, its page at the entry url with the number filled in and the text of a
// report cut to what is kept.
func newVersion(id domain.TaskID, n int, output string, in PublishInput, now time.Time) domain.ResultVersion {
	url := entryURL(in.EntryURL, n)
	summary := in.Summary
	if in.Report {
		summary = domain.CutReport(summary, domain.MaxKeptReportChars, url)
	}
	return domain.ResultVersion{Task: id, N: n, Output: output, EntryURL: url, Line: in.Line, Summary: summary, Digest: in.Digest, PublishedAt: now, Manifest: in.Manifest}
}

func entryURL(pattern string, n int) string {
	return strings.ReplaceAll(pattern, EntryURLVersion, strconv.Itoa(n))
}

// includedVersions are the versions of the tables the report of v includes, numbered after v, each opening on its table
// drawn from its own entry among the same files. A table its output's newest standing version already shows makes none,
// so the same table under a reworded report stays one version, and one that version no longer shows stands again.
func includedVersions(versions []domain.ResultVersion, v domain.ResultVersion, in PublishInput) []domain.ResultVersion {
	var made []domain.ResultVersion
	for _, inc := range in.included {
		digest := includedDigest(inc, *in.Manifest)
		if shows(versions, inc.Output, digest) {
			continue
		}
		n := v.N + 1 + len(made)
		if slices.ContainsFunc(versions, func(x domain.ResultVersion) bool { return x.Digest == digest }) {
			digest += " again in " + strconv.Itoa(n)
		}
		m := domain.ResultManifest{Entry: inc.Entry, Files: in.Manifest.Files}
		made = append(made, domain.ResultVersion{
			Task: v.Task, N: n, Output: inc.Output, EntryURL: entryURL(in.EntryURL, n), Line: inc.Line, Summary: inc.Drawn, Digest: digest, PublishedAt: v.PublishedAt, Manifest: &m,
		})
	}
	return made
}

// shows says the newest standing version of output is the table digest names, made the first time or again.
func shows(versions []domain.ResultVersion, output, digest string) bool {
	for _, s := range domain.StandingOutputs(versions) {
		if s.Output == output {
			return s.Digest == digest || strings.HasPrefix(s.Digest, digest+" again in ")
		}
	}
	return false
}

// includedDigest names an included table by its output and the files it is drawn from: its entry and each file its cells
// name, each with its sum.
func includedDigest(inc domain.Included, m domain.ResultManifest) string {
	sum := sha256.New()
	files := slices.Compact(slices.Sorted(slices.Values(inc.Files)))
	for _, p := range append([]string{inc.Entry}, files...) {
		f, _ := m.File(p)
		sum.Write([]byte(strconv.Itoa(len(p)) + ":" + p + " " + f.Sum.String() + "\n"))
	}
	return "included " + inc.Output + " " + hex.EncodeToString(sum.Sum(nil))
}

// publishedRows are the published rows of v and of the table versions it includes. Each records how the task's cases
// stand once all of them are in and the versions v withdraws are taken back.
func publishedRows(versions []domain.ResultVersion, v domain.ResultVersion, included []domain.ResultVersion, in PublishInput, withdraw []domain.Withdrawal) []row {
	made := append([]domain.ResultVersion{v}, included...)
	spec := domain.TaskSpec{Results: in.Words, Outputs: in.Declared}
	table, _ := spec.StandingCases(versionsAfter(versions, made, withdraw))
	cases, words := table.CaseRows(), spec.Words()
	all := append(slices.Clone(versions), made...)
	rows := make([]row, len(made))
	for i, x := range made {
		d := domain.PublishedData{
			Version: x.N, Output: x.Output, Rev: domain.OutputRev(all, x.N), File: x.Manifest.EntryFile(), Line: x.Line, Summary: x.Summary, EntryURL: x.EntryURL, Files: x.Manifest != nil, Report: true,
			Raised: domain.RaisedCounts(cases, words), Counts: domain.WordCounts(cases, words), Worst: domain.WorstOutcome(cases),
		}
		if i == 0 {
			d.Report, d.Withdrew = in.Report, withdraw
		}
		rows[i] = row{domain.KindPublished, d}
	}
	return rows
}

// versionsAfter are versions once made are in and the versions the first of them withdraws are taken back.
func versionsAfter(versions, made []domain.ResultVersion, withdraw []domain.Withdrawal) []domain.ResultVersion {
	after := append(slices.Clone(versions), made...)
	for _, w := range withdraw {
		if i := slices.IndexFunc(after, func(x domain.ResultVersion) bool { return x.N == w.Version }); i >= 0 {
			after[i].WithdrawnBy = made[0].N
		}
	}
	return after
}
