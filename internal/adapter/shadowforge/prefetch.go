package shadowforge

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// prefetch fetches from the forge, in one fetch, each object a fetch from the copy wants that the blobless copy
// lacks, as a checkout's files: git upload-pack would fetch them one at a time. It gives the request back unread.
func (g *Git) prefetch(r *http.Request, env []string) (*http.Request, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("read the fetch: %w", err)
	}
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))
	plain := body
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("read the fetch: %w", err)
		}
		if plain, err = io.ReadAll(zr); err != nil {
			return nil, fmt.Errorf("read the fetch: %w", err)
		}
	}
	missing, err := g.missing(r.Context(), wants(plain))
	if err != nil || len(missing) == 0 {
		return r, err
	}
	return r, g.fetch(r.Context(), env, missing)
}

// wants are the objects a fetch's pkt-lines ask for.
func wants(pkts []byte) []string {
	var out []string
	for len(pkts) >= 4 {
		n, err := strconv.ParseUint(string(pkts[:4]), 16, 16)
		if err != nil || int(n) > len(pkts) {
			break
		}
		if n < 4 {
			pkts = pkts[4:]
			continue
		}
		if f := strings.Fields(string(pkts[4:n])); len(f) > 1 && f[0] == "want" {
			out = append(out, f[1])
		}
		pkts = pkts[n:]
	}
	return out
}

// missing are those of oids the copy does not hold, read without fetching them.
func (g *Git) missing(ctx context.Context, oids []string) ([]string, error) {
	if len(oids) == 0 {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch-check")
	cmd.Dir, cmd.Stdin = g.repo, strings.NewReader(strings.Join(oids, "\n")+"\n")
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, append(gitEnv, "GIT_NO_LAZY_FETCH=1")...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	var lack []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if oid, ok := strings.CutSuffix(line, " missing"); ok {
			lack = append(lack, oid)
		}
	}
	return lack, nil
}

// fetch fetches oids from the forge into the copy in one fetch, as git's own lazy fetch does.
func (g *Git) fetch(ctx context.Context, env, oids []string) error {
	cmd := exec.CommandContext(ctx, "git", "-c", "fetch.negotiationAlgorithm=noop", "fetch", "-q", "origin",
		"--no-tags", "--no-write-fetch-head", "--recurse-submodules=no", "--filter=blob:none", "--stdin")
	cmd.Dir, cmd.Stdin = g.repo, strings.NewReader(strings.Join(oids, "\n")+"\n")
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("fetch %d objects from the forge: %s", len(oids), strings.TrimSpace(string(out)))
	}
	return nil
}
