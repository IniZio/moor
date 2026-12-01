package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// toBox is how box read says the line goes to the Box: it ran nothing, or only readers whose output it threw away.
const toBox = 200

// reading is how box read runs a line on the desk. lookup finds a reader's program; self is the box binary, which
// confines each program before it runs when confine is set.
type reading struct {
	roots   []string
	env     []string
	limit   time.Duration
	maxOut  int
	confine bool
	self    string
	lookup  func(name string) (string, error)
}

var deskRoots = []string{"/workspace", "/skills", "/share"}

// readerEnv is the whole environment of a reader: no task token, no placeholder, and git told to run nothing the
// repository configures and to reach no remote.
func readerEnv(home string) []string {
	return []string{
		"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + home, "LANG=C.UTF-8", "TERM=dumb", "PAGER=cat", "GIT_PAGER=cat",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=none",
		"GIT_NO_LAZY_FETCH=1", "GIT_LFS_SKIP_SMUDGE=1",
	}
}

func lookupIn(dirs ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, d := range dirs {
			p := filepath.Join(d, name)
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
				return p, nil
			}
		}
		return "", fmt.Errorf("%s: not installed on the desk", name)
	}
}

var errRefused = errors.New("not a desk read")

// capped keeps the first max bytes written to it, then fails the writer, as a closed pipe would.
type capped struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.max - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		c.over = true
		return max(room, 0), io.ErrShortWrite
	}
	c.buf.Write(p)
	return len(p), nil
}

// read runs line on the desk from dir and gives its exit status, or toBox with nothing written. Its output is held
// until it ends, so a reader refused after globbing leaves nothing behind for the Box's run to repeat.
func (rd reading) read(line, dir string, stdout, stderr io.Writer) int {
	f, cwdFile, echo, ok := deskParse(line)
	if dir, ok = rd.start(f, dir, ok); !ok {
		return toBox
	}
	out, errOut := &capped{max: rd.maxOut}, &capped{max: rd.maxOut}
	var refused atomic.Bool
	r, err := rd.runner(dir, out, errOut, &refused)
	if err != nil {
		return toBox
	}
	ctx, cancel := context.WithTimeout(context.Background(), rd.limit)
	defer cancel()
	err = r.Run(ctx, f)
	if refused.Load() {
		return toBox
	}
	_, _ = stdout.Write(out.buf.Bytes())
	_, _ = stderr.Write(errOut.buf.Bytes())
	if out.over || errOut.over {
		say(stderr, "moor: the output was cut at %d bytes\n", rd.maxOut)
	}
	code := rd.status(ctx, err, stderr)
	if echo != "" {
		_, _ = io.WriteString(stdout, echoed(echo, code))
		code = 0
	}
	if code == 0 && cwdFile != "" {
		keepFolder(cwdFile, r.Dir)
	}
	return code
}

// start is the folder a parsed line runs from: dir within the roots, or any, since a line that first changes to a
// folder by its full path runs nothing where it started.
func (rd reading) start(f *syntax.File, dir string, parsed bool) (string, bool) {
	switch {
	case !parsed:
		return "", false
	case within(rd.roots, dir):
		return dir, true
	}
	return "/", filepath.IsAbs(leadingCd(f))
}

func keepFolder(cwdFile, dir string) {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		_ = os.WriteFile(cwdFile, []byte(real+"\n"), 0o600)
	}
}

// deskParse is the command of line to run on the desk, the folder file and the text of an exit echo after it.
func deskParse(line string) (f *syntax.File, cwdFile, echo string, ok bool) {
	cmd, cwdFile := innerCommand(line)
	if head, text, isEcho := exitEcho(cmd); isEcho {
		cmd, echo = head, text
	}
	f, ok = deskLine(cmd)
	return f, cwdFile, echo, ok
}

// runner is a shell that checks each command again once globbing has made its words, opens only /dev/null and runs
// readers through exec. A refusal halts it and marks refused.
func (rd reading) runner(dir string, out, errOut io.Writer, refused *atomic.Bool) (*interp.Runner, error) {
	r, err := interp.New(
		interp.Dir(dir), interp.Env(expand.ListEnviron(rd.env...)), interp.StdIO(nil, out, errOut),
		interp.CallHandler(func(ctx context.Context, args []string) ([]string, error) {
			if rd.allowed(interp.HandlerCtx(ctx).Dir, args) {
				return args, nil
			}
			refused.Store(true)
			return nil, errRefused
		}),
		interp.OpenHandler(func(ctx context.Context, path string, flag int, perm os.FileMode) (io.ReadWriteCloser, error) {
			if path != "/dev/null" {
				refused.Store(true)
				return nil, errRefused
			}
			return interp.DefaultOpenHandler()(ctx, path, flag, perm)
		}),
		interp.ExecHandlers(func(interp.ExecHandlerFunc) interp.ExecHandlerFunc {
			return func(ctx context.Context, args []string) error {
				err := rd.exec(ctx, args)
				if errors.Is(err, errRefused) {
					refused.Store(true)
				}
				return err
			}
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("desk shell: %w", err)
	}
	return r, nil
}

func (rd reading) allowed(dir string, args []string) bool {
	if args[0] == "cd" {
		if len(args) != 2 {
			return false
		}
		// A failed cd would leave the rest of a ; list running where it started, so it goes to the Box instead.
		st, err := os.Stat(absFrom(dir, args[1]))
		return err == nil && st.IsDir() && within(rd.roots, absFrom(dir, args[1]))
	}
	return readable(args)
}

func (rd reading) status(ctx context.Context, err error, stderr io.Writer) int {
	var status interp.ExitStatus
	switch {
	case ctx.Err() != nil:
		say(stderr, "moor: stopped after %s on the desk; run a longer command where it starts the Box\n", rd.limit)
		return 124
	case errors.As(err, &status):
		return int(status)
	case err != nil:
		say(stderr, "moor: %v\n", err)
		return 1
	}
	return 0
}

// exec runs one reader in its own process group, killed whole when the line runs out of time.
func (rd reading) exec(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	path, err := rd.lookup(args[0])
	if err != nil {
		say(hc.Stderr, "%v\n", err)
		return interp.ExitStatus(127)
	}
	c := rd.command(ctx, path, hc.Dir, args)
	c.Stdin, c.Stdout, c.Stderr = hc.Stdin, hc.Stdout, hc.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	err = c.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee) && args[0] == "git" && rd.partialClone(ctx, path, hc.Dir):
		// Each git words a blob left on the forge its own way, so the Box, which can fetch it, runs any failed read.
		return errRefused
	case errors.As(err, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return interp.ExitStatus(128 + uint8(ws.Signal()))
		}
		return interp.ExitStatus(uint8(ee.ExitCode()))
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		say(hc.Stderr, "%v\n", err)
		return interp.ExitStatus(126)
	}
	return nil
}

func (rd reading) command(ctx context.Context, path, dir string, args []string) *exec.Cmd {
	var c *exec.Cmd
	if rd.confine {
		c = exec.CommandContext(ctx, rd.self, append([]string{"confine", path}, args...)...)
	} else {
		c = exec.CommandContext(ctx, path, args[1:]...)
		c.Args = args
	}
	c.Env, c.Dir = rd.env, dir
	return c
}

// partialClone reports whether the repository at dir has a promisor remote, so a blob may be missing on the desk.
func (rd reading) partialClone(ctx context.Context, git, dir string) bool {
	return rd.command(ctx, git, dir, []string{"git", "config", "--get-regexp", `^(remote\..+\.promisor|extensions\.partialclone)$`}).Run() == nil
}

func absFrom(dir, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return path
}

// within reports whether path, with its links resolved, is one of roots or under one.
func within(roots []string, path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, r := range roots {
		if real == r || strings.HasPrefix(real, strings.TrimSuffix(r, "/")+"/") {
			return true
		}
	}
	return false
}
