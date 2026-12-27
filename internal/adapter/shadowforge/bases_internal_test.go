package shadowforge

import (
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
}

func (f *fakeGit) bases(max int) bases {
	return bases{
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
				return errors.New("the forge refused")
			}
			return nil
		},
		again: func() (io.Reader, error) { return strings.NewReader("push"), nil },
		max:   max,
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
