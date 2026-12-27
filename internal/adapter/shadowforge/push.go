package shadowforge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// PushTime is the most one push may take, all its rounds together.
const PushTime = 2 * time.Minute

// couldNotSave is the reason the copy's hook refuses a push with when the copy could not save it.
const couldNotSave = "the Try's copy could not be saved"

// refuseEnv tells the copy's hook to refuse every ref of a push, its value the reason.
const refuseEnv = "MOOR_REFUSE"

// push answers a push only after its save, and every answer is one git wrote. git takes the push in the clone. When a
// ref moved the copy saves; when that save loses to another proxy's, it loads the newer copy and gives git the same
// push again, so git refuses a ref that moved in the arm with its own answer to a tie and takes any other.
// When the save fails for another reason, or loses saveTries times, the clone goes back to the stored copy and git
// answers the push with the hook refusing it. Past PushTime the copy ends git and answers 504.
func (sh *Shadow) push(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), sh.pushTime)
	defer cancel()
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(sh.pushTime))
	answer, err := sh.land(ctx, r)
	if err != nil {
		sh.reset(context.WithoutCancel(r.Context()))
		if ctx.Err() != nil {
			w.Header().Set("X-Deny-Reason", string(domain.DenyShadowSlow))
			http.Error(w, fmt.Sprintf("the Try's copy gives one push %s, and git had not answered this one: it holds nothing of it", sh.pushTime), http.StatusGatewayTimeout)
			return
		}
		http.Error(w, "the Try's copy holds nothing of this push: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(answer)
}

// land runs the push of r through git and saves it, and gives the answer git wrote for it.
func (sh *Shadow) land(ctx context.Context, r *http.Request) ([]byte, error) {
	body, kept, err := sh.spool(r)
	if err != nil {
		return nil, err
	}
	defer kept.close()
	protocol := r.Header.Get("Git-Protocol")
	answer, moved, err := sh.takeWithBases(ctx, body, kept, protocol)
	for try := 1; err == nil && moved; try++ {
		saved := sh.save(ctx)
		if saved == nil {
			return answer, nil
		}
		if body, err = kept.again(); err != nil {
			return nil, err
		}
		if try == saveTries || !sh.loadNewer(ctx, saved) {
			sh.reset(ctx)
			return sh.git.receive(ctx, body, protocol, couldNotSave)
		}
		answer, moved, err = sh.takeWithBases(ctx, body, kept, protocol)
	}
	return answer, err
}

// loadNewer loads the newer stored copy that a save lost to, and is false when the save failed for another reason or
// the load failed.
func (sh *Shadow) loadNewer(ctx context.Context, saved error) bool {
	return errors.Is(saved, domain.ErrCopyMoved) && sh.sync(ctx) == nil
}

// unfetched finds, in git's answer to a push, the object its unpack could not fetch from the forge. git since 2.51
// refuses that lazy fetch of a thin pack's base inside receive-pack's quarantine.
var unfetched = regexp.MustCompile(`could not fetch ([0-9a-f]{40,64}) from promisor remote`)

// takeWithBases is take, which, when git could not fetch a base of the push's thin pack that the blobless copy lacks,
// fetches it outside the quarantine and gives git the push again. A base the forge does not give leaves git's answer.
func (sh *Shadow) takeWithBases(ctx context.Context, body io.Reader, kept *spool, protocol string) ([]byte, bool, error) {
	fetched := map[string]bool{}
	for {
		answer, moved, err := sh.take(ctx, body, protocol)
		m := unfetched.FindSubmatch(answer)
		if err != nil || moved || m == nil || fetched[string(m[1])] {
			return answer, moved, err
		}
		fetched[string(m[1])] = true
		if env, err := sh.git.env(ctx); err != nil || sh.git.fetch(ctx, env, []string{string(m[1])}) != nil {
			return answer, false, nil //nolint:nilerr // git's own answer says why the push failed
		}
		if body, err = kept.again(); err != nil {
			return nil, false, err
		}
	}
}

// take gives git the push body, and is true when git moved a ref.
func (sh *Shadow) take(ctx context.Context, body io.Reader, protocol string) ([]byte, bool, error) {
	before, err := sh.git.refs(ctx)
	if err != nil {
		return nil, false, err
	}
	answer, err := sh.git.receive(ctx, body, protocol, "")
	if err != nil {
		return nil, false, err
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return nil, false, fmt.Errorf("read the push: %w", err)
	}
	after, err := sh.git.refs(ctx)
	if err != nil {
		return nil, false, err
	}
	return answer, !maps.Equal(before, after), nil
}

// spool is the body of the push r as git reads it, kept in a file in the copy's folder so git can read it again.
func (sh *Shadow) spool(r *http.Request) (io.Reader, *spool, error) {
	f, err := os.CreateTemp(filepath.Dir(sh.git.repo), "push-*")
	if err != nil {
		return nil, nil, fmt.Errorf("keep the push: %w", err)
	}
	kept := &spool{f: f, left: sh.maxBody}
	return io.TeeReader(r.Body, kept), kept, nil
}

// spool keeps a push's body as git reads it, so git can read it again, up to left bytes.
type spool struct {
	f    *os.File
	n    int64
	left int64
}

func (s *spool) Write(p []byte) (int, error) {
	if s.left < int64(len(p)) {
		s.left = -1
		return len(p), nil
	}
	n, err := s.f.Write(p)
	s.n, s.left = s.n+int64(n), s.left-int64(n)
	if err != nil {
		return n, fmt.Errorf("keep the push: %w", err)
	}
	return n, nil
}

func (s *spool) close() {
	_ = s.f.Close()
	_ = os.Remove(s.f.Name())
}

// again is the body from its start, for git to read once more.
func (s *spool) again() (io.Reader, error) {
	if s.left < 0 {
		return nil, errors.New("the push is too large to give git again")
	}
	return io.NewSectionReader(s.f, 0, s.n), nil
}

// receive gives git receive-pack the push body and gives the answer git wrote. refuse, when set, is the reason the
// copy's hook refuses every ref with. git and every process it starts run in a process group of their own, which
// ends at ctx's end.
func (g *Git) receive(ctx context.Context, body io.Reader, protocol, refuse string) ([]byte, error) {
	env, err := g.env(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "receive-pack", "--stateless-rpc", g.repo)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	if protocol != "" {
		cmd.Env = append(cmd.Env, "GIT_PROTOCOL="+protocol)
	}
	if refuse != "" {
		cmd.Env = append(cmd.Env, refuseEnv+"="+refuse)
	}
	var out, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = body, &out, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("git receive-pack: %w", ctx.Err())
		}
		return nil, fmt.Errorf("git receive-pack: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}
