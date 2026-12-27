package shadowforge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// unpacker is git's answer to a push whose unpack could not fetch oid, as git 2.56 words it in the side band.
func unpacker(oid string) []byte {
	var b strings.Builder
	pkt := func(band byte, s string) { fmt.Fprintf(&b, "%04x%c%s", len(s)+5, band, s) }
	pkt(2, "error: ref updates forbidden inside quarantine environment\n")
	pkt(2, "fatal: could not fetch "+oid+" from promisor remote\n")
	pkt(1, "0030unpack unpack-objects abnormal exit\n0000")
	b.WriteString("0000")
	return []byte(b.String())
}

func oid(n int) string { return fmt.Sprintf("%040x", n) }

// fakeGit gives takes of git's answers in turn, and records the fetches: the last answer repeats.
type fakeGit struct {
	answers [][]byte
	takes   int
	fetched []string
	failOn  string
	// failWith is the error of the fetch of failOn, a refusal when nil.
	failWith error
}

func (f *fakeGit) bases(max int) *bases {
	return &bases{
		take: func(io.Reader) ([]byte, bool, error) {
			a := f.answers[min(f.takes, len(f.answers)-1)]
			f.takes++
			if f.takes > 20 {
				return nil, false, errors.New("git was given the push 20 times")
			}
			return a, false, nil
		},
		fetch: func(oid string) error {
			f.fetched = append(f.fetched, oid)
			if oid == f.failOn {
				return cmp.Or(f.failWith, errors.New("the forge refused"))
			}
			return nil
		},
		again:  func() (io.Reader, error) { return strings.NewReader("push"), nil },
		max:    max,
		within: PushTime,
	}
}

func landed() []byte { return []byte("000eunpack ok\n0000") }

func TestBasesAreFetchedOneByOneAndThePushLands(t *testing.T) {
	f := &fakeGit{answers: [][]byte{unpacker(oid(1)), unpacker(oid(2)), landed()}}
	answer, moved, err := f.bases(5).run(strings.NewReader("push"))
	if err != nil || moved || string(answer) != string(landed()) || strings.Join(f.fetched, " ") != oid(1)+" "+oid(2) || f.takes != 3 {
		t.Errorf("got answer %q moved %v err %v, took %d, fetched %v", answer, moved, err, f.takes, f.fetched)
	}
}

// split is git's answer to a push whose unpack could not fetch oid, with git's line split across two band-2 packets
// after its first cut bytes, as git 2.56 sometimes sends it.
func split(oid string, cut int) []byte {
	line := "fatal: could not fetch " + oid + " from promisor remote\n"
	var b strings.Builder
	pkt := func(band byte, s string) { fmt.Fprintf(&b, "%04x%c%s", len(s)+5, band, s) }
	pkt(2, "error: ref updates forbidden inside quarantine environment\n")
	pkt(2, line[:cut])
	pkt(2, line[cut:])
	pkt(1, "0030unpack unpack-objects abnormal exit\n0000")
	b.WriteString("0000")
	return []byte(b.String())
}

func TestALineSplitAcrossTwoPacketsIsReadAsOneLine(t *testing.T) {
	afterFrom := split(oid(1), len("fatal: could not fetch "+oid(1)+" from "))
	if !strings.Contains(string(afterFrom), " from 0015\x02promisor remote\n") {
		t.Fatalf("the split after from is %q, want the second packet to start 0015\\x02promisor remote", afterFrom)
	}
	for name, answer := range map[string][]byte{
		"after from":         afterFrom,
		"inside the file id": split(oid(1), len("fatal: could not fetch ")+12),
	} {
		f := &fakeGit{answers: [][]byte{answer, landed()}}
		got, _, err := f.bases(5).run(strings.NewReader("push"))
		if err != nil || string(got) != string(landed()) || strings.Join(f.fetched, " ") != oid(1) || f.takes != 2 {
			t.Errorf("split %s: got answer %q err %v, took %d, fetched %v, want %s fetched and the push landed", name, got, err, f.takes, f.fetched, oid(1))
		}
	}
}

func TestAGitThatWordsTheLineOtherwiseGetsOneTryAndItsOwnAnswer(t *testing.T) {
	reworded := []byte(strings.ReplaceAll(string(unpacker(oid(1))), "could not fetch", "unable to get"))
	f := &fakeGit{answers: [][]byte{reworded}}
	answer, _, err := f.bases(5).run(strings.NewReader("push"))
	if err != nil || string(answer) != string(reworded) || f.takes != 1 || len(f.fetched) != 0 {
		t.Errorf("got answer %q err %v, took %d, fetched %v, want git's answer after one take and no fetch", answer, err, f.takes, f.fetched)
	}
}

func TestAFileGitStillCannotFetchAfterTheFetchEndsTheLoopWithGitsAnswer(t *testing.T) {
	f := &fakeGit{answers: [][]byte{unpacker(oid(1))}}
	answer, _, err := f.bases(5).run(strings.NewReader("push"))
	if err != nil || string(answer) != string(unpacker(oid(1))) || f.takes != 2 || len(f.fetched) != 1 {
		t.Errorf("got answer %q err %v, took %d, fetched %v, want git's answer after two takes and one fetch", answer, err, f.takes, f.fetched)
	}
}

func TestAFailedFetchLeavesGitsAnswer(t *testing.T) {
	f := &fakeGit{answers: [][]byte{unpacker(oid(1)), landed()}, failOn: oid(1)}
	answer, _, err := f.bases(5).run(strings.NewReader("push"))
	if err != nil || string(answer) != string(unpacker(oid(1))) || f.takes != 1 {
		t.Errorf("got answer %q err %v, took %d, want git's answer after one take", answer, err, f.takes)
	}
}

func TestPastMaxFilesTheAnswerSaysWhyInTheSideBand(t *testing.T) {
	var answers [][]byte
	for i := range 10 {
		answers = append(answers, unpacker(oid(i)))
	}
	f := &fakeGit{answers: answers}
	answer, _, err := f.bases(3).run(strings.NewReader("push"))
	if err != nil || len(f.fetched) != 3 || f.takes != 4 {
		t.Fatalf("got err %v, took %d, fetched %d, want 4 takes and 3 fetches", err, f.takes, len(f.fetched))
	}
	want := "holds no old version of more than 3 files this push changes"
	if !strings.HasPrefix(string(answer[4:]), "\x02the Try's copy of GitHub "+want) || !strings.HasSuffix(string(answer), string(unpacker(oid(3)))) {
		t.Errorf("the answer is %q, want git's answer after a side band line that says %q", answer, want)
	}
	n := 0
	if _, err := fmt.Sscanf(string(answer[:4]), "%04x", &n); err != nil || n != len(answer[:strings.Index(string(answer), string(unpacker(oid(3))))]) {
		t.Errorf("the line's length prefix %q does not fit the line", answer[:4])
	}
}

func TestAnAnswerWithNoSideBandStaysAsGitWroteIt(t *testing.T) {
	plain := []byte("000eunpack ok\n0000")
	if got := say(plain, "more"); string(got) != string(plain) {
		t.Errorf("say changed an answer with no side band: %q", got)
	}
}

func TestOnePushHasOneBudgetOfFilesOverEveryRound(t *testing.T) {
	f := &fakeGit{answers: [][]byte{unpacker(oid(1)), unpacker(oid(2)), landed(), unpacker(oid(3)), unpacker(oid(4)), landed()}}
	b := f.bases(3)
	if answer, _, err := b.run(strings.NewReader("push")); err != nil || string(answer) != string(landed()) {
		t.Fatalf("the first round gave %q %v, want it landed", answer, err)
	}
	answer, _, err := b.run(strings.NewReader("push"))
	if err != nil || len(f.fetched) != 3 || !strings.Contains(string(answer), "holds no old version of more than 3 files this push changes") {
		t.Errorf("the second round gave %q %v after %d fetches, want a refusal after 3 fetches in all", answer, err, len(f.fetched))
	}
}

func TestAFetchThePushTimeEndsSaysTimeEndedItNotTheCount(t *testing.T) {
	f := &fakeGit{answers: [][]byte{unpacker(oid(1)), unpacker(oid(2))}, failOn: oid(2), failWith: fmt.Errorf("git fetch: signal: killed: %w", context.DeadlineExceeded)}
	answer, moved, err := f.bases(5).run(strings.NewReader("push"))
	want := "\x02the Try's copy of GitHub gives one push 2m0s, and it ran out while fetching old versions of the files this push changes, 1 fetched"
	if err != nil || moved || !strings.HasPrefix(string(answer[4:]), want) || strings.Contains(string(answer), "more than") {
		t.Errorf("got answer %q moved %v err %v, want a line that says %q", answer, moved, err, want)
	}
}
