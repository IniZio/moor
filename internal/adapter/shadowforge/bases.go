package shadowforge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"
)

// MaxBases is the most old files one push may need fetched from GitHub. git names one missing file per try and
// unpacks the push again after each, so 50 files took 5.9 s on a local forge and 100 took 39 s.
const MaxBases = 50

// unfetched finds, in the text git showed the pusher, the file its unpack could not fetch from GitHub. git since 2.51
// batches the ref updates of every fetch, so a fetch inside receive-pack's quarantine, where refs may not change,
// always fails.
var unfetched = regexp.MustCompile(`could not fetch ([0-9a-f]{40,64}) from promisor remote`)

// bases takes a push whose thin pack names old files that the blobless copy lacks. One bases serves one push, every
// round of it.
type bases struct {
	// take gives git the push body, and is true when git moved a ref.
	take func(io.Reader) ([]byte, bool, error)
	// fetch fetches one object from GitHub into the copy. Its error wraps context.DeadlineExceeded when the push's
	// time ran out.
	fetch func(oid string) error
	// again is the push body from its start.
	again func() (io.Reader, error)
	// max is the most files the push may have fetched over all its rounds, and fetched how many it has.
	max, fetched int
	// within is the time the push has, all its rounds together.
	within time.Duration
}

// run is take, which, when git could not fetch a file of the push's thin pack, fetches it outside the quarantine and
// gives git the push again. Git's own answer stands when it names no such file, when the fetch fails, or when git still
// cannot fetch a file that was fetched. Past max files, or past the push's time, the answer carries a line that says why.
func (b *bases) run(body io.Reader) ([]byte, bool, error) {
	tried := map[string]bool{}
	for {
		answer, moved, err := b.take(body)
		if err != nil || moved {
			return answer, moved, err
		}
		if end := b.fetchLacking(answer, tried); end != nil {
			return end, false, nil
		}
		if body, err = b.again(); err != nil {
			return nil, false, err
		}
	}
}

// fetchLacking fetches the file git's answer says its unpack could not fetch, and is nil when it did. Otherwise it is
// the answer the push ends with.
func (b *bases) fetchLacking(answer []byte, tried map[string]bool) []byte {
	oid := lacking(answer)
	if oid == "" || tried[oid] {
		return answer
	}
	if b.fetched == b.max {
		return say(answer, fmt.Sprintf("the Try's copy of GitHub holds no old version of more than %d files this push changes: push fewer files at once", b.max))
	}
	tried[oid] = true
	if err := b.fetch(oid); err != nil {
		return b.unfetchable(answer, err)
	}
	b.fetched++
	return nil
}

// unfetchable is git's answer after a fetch of an old file failed with err, with a line that says so when the push's
// time ran out.
func (b *bases) unfetchable(answer []byte, err error) []byte {
	if !errors.Is(err, context.DeadlineExceeded) {
		return answer
	}
	return say(answer, fmt.Sprintf("the Try's copy of GitHub gives one push %s, and it ran out while fetching old versions of the files this push changes, %d fetched: push fewer files at once", b.within, b.fetched))
}

// lacking is the file git's answer to a push says its unpack could not fetch, or "" when it names none.
func lacking(answer []byte) string {
	if m := unfetched.FindStringSubmatch(progress(answer)); m != nil {
		return m[1]
	}
	return ""
}

// progress is the text git showed the pusher in its answer to a push: the payloads of the answer's band-2 pkt-lines,
// joined. receive-pack relays that text 128 bytes a read, so a line may end in the next packet. An answer with no side
// band has none.
func progress(answer []byte) string {
	var text strings.Builder
	s := pktline.NewScanner(bytes.NewReader(answer))
	for s.Scan() {
		if p := s.Bytes(); len(p) > 0 && sideband.Channel(p[0]) == sideband.ProgressMessage {
			text.Write(p[1:])
		}
	}
	return text.String()
}

// say puts a line in git's answer to a push, in the side band that git shows the pusher as "remote: ...". An answer with no
// side band stays as git wrote it.
func say(answer []byte, line string) []byte {
	if len(answer) < 5 || answer[4] < 1 || answer[4] > 3 {
		return answer
	}
	return append(fmt.Appendf(nil, "%04x\x02%s\n", len(line)+6, line), answer...)
}

// bases is a fetcher of old files for one push, over all its rounds.
func (sh *Shadow) bases(ctx context.Context, kept *spool, protocol string) *bases {
	return &bases{
		take: func(body io.Reader) ([]byte, bool, error) { return sh.take(ctx, body, protocol) },
		fetch: func(oid string) error {
			env, err := sh.git.env(ctx)
			if err == nil {
				err = sh.git.fetch(ctx, env, []string{oid})
			}
			if err != nil && ctx.Err() != nil {
				return fmt.Errorf("%w: %w", err, ctx.Err())
			}
			if err == nil {
				sh.basesFetched.Add(1)
			}
			return err
		},
		again:  kept.again,
		max:    sh.maxBases,
		within: sh.pushTime,
	}
}
