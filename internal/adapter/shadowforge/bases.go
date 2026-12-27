package shadowforge

import (
	"context"
	"fmt"
	"io"
	"regexp"
)

// MaxBases is the most old files one push may need fetched from GitHub. git names one missing file per try and
// unpacks the push again after each, so 50 files took 5.9 s on a local forge and 100 took 39 s.
const MaxBases = 50

// unfetched finds, in git's answer to a push, the file its unpack could not fetch from GitHub. git since 2.51 batches
// the ref updates of every fetch, so a fetch inside receive-pack's quarantine, where refs may not change, always fails.
var unfetched = regexp.MustCompile(`could not fetch ([0-9a-f]{40,64}) from promisor remote`)

// bases takes a push whose thin pack names old files that the blobless copy lacks.
type bases struct {
	// take gives git the push body, and is true when git moved a ref.
	take func(io.Reader) ([]byte, bool, error)
	// fetch fetches one object from GitHub into the copy.
	fetch func(oid string) error
	// again is the push body from its start.
	again func() (io.Reader, error)
	max   int
}

// run is take, which, when git could not fetch a file of the push's thin pack, fetches it outside the quarantine and
// gives git the push again. Git's own answer stands when it names no such file, when the fetch fails, or when git still
// cannot fetch a file that was fetched. Past max files the answer carries a line that says why.
func (b bases) run(body io.Reader) ([]byte, bool, error) {
	fetched := map[string]bool{}
	for {
		answer, moved, err := b.take(body)
		m := unfetched.FindSubmatch(answer)
		if err != nil || moved || m == nil || fetched[string(m[1])] {
			return answer, moved, err
		}
		if len(fetched) == b.max {
			return say(answer, fmt.Sprintf("the Try's copy of GitHub holds no old version of more than %d files this push changes: push fewer files at once", b.max)), false, nil
		}
		fetched[string(m[1])] = true
		if b.fetch(string(m[1])) != nil {
			return answer, false, nil
		}
		if body, err = b.again(); err != nil {
			return nil, false, err
		}
	}
}

// say puts a line in git's answer to a push, in the side band that git shows the pusher as "remote: ...". An answer with no
// side band stays as git wrote it.
func say(answer []byte, line string) []byte {
	if len(answer) < 5 || answer[4] < 1 || answer[4] > 3 {
		return answer
	}
	return append(fmt.Appendf(nil, "%04x\x02%s\n", len(line)+6, line), answer...)
}

// takeWithBases is take for a push that may need old files fetched first.
func (sh *Shadow) takeWithBases(ctx context.Context, body io.Reader, kept *spool, protocol string) ([]byte, bool, error) {
	return bases{
		take: func(body io.Reader) ([]byte, bool, error) { return sh.take(ctx, body, protocol) },
		fetch: func(oid string) error {
			env, err := sh.git.env(ctx)
			if err != nil {
				return err
			}
			return sh.git.fetch(ctx, env, []string{oid})
		},
		again: kept.again,
		max:   sh.maxBases,
	}.run(body)
}
