package cli

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// The marker lines around the block moor ssh-config owns in ~/.ssh/config.
const (
	sshBegin = "# moor ssh-config begin"
	sshEnd   = "# moor ssh-config end"
)

// boxUser is the user a Box's SSH server lets in.
const boxUser = "rootless"

var errNoSSHKey = errors.New("no key for ssh, run moor ssh-config")

func (e Env) sshKey() string { return filepath.Join(e.ConfigDir, "moor", "ssh", "id_ed25519") }

// sshConfig is moor ssh-config: sshSetup, or with --print only showing the block.
func sshConfig(args []string, env Env) error {
	fs := flag.NewFlagSet("ssh-config", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	show := fs.Bool("print", false, "show the block and write nothing")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("ssh-config: %w", err)
	}
	return sshSetup(env, *show)
}

// sshSetup writes the block for *.moor into ~/.ssh/config, or with show only shows it, and makes the key it names
// when there is none. Moor login runs it too.
func sshSetup(env Env, show bool) error {
	home := env.Getenv("HOME")
	if home == "" {
		return errors.New("ssh-config: HOME is not set, so there is no ~/.ssh/config to write")
	}
	moor, err := os.Executable()
	if err != nil {
		return fmt.Errorf("ssh-config: find this moor: %w", err)
	}
	block := sshBlock(moor, env.sshKey())
	if show {
		_, _ = io.WriteString(env.Out, block)
		return nil
	}
	if err := makeSSHKey(env.sshKey()); err != nil {
		return err
	}
	conf := filepath.Join(home, ".ssh", "config")
	old, err := os.ReadFile(conf)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ssh-config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(conf), 0o700); err != nil {
		return fmt.Errorf("ssh-config: %w", err)
	}
	if err := os.WriteFile(conf, []byte(withBlock(string(old), block)), 0o600); err != nil {
		return fmt.Errorf("ssh-config: %w", err)
	}
	_, _ = fmt.Fprintf(env.Out, "Wrote the block for *.moor in %s.\nNow type ssh t<task>.moor for a task's first Box, or ssh t<task>-<box>.moor for a named one.\n", conf)
	return nil
}

func sshBlock(moor, key string) string {
	return sshBegin + `
Host *.moor
  ProxyCommand "` + moor + `" ssh --stdio %h
  User ` + boxUser + `
  IdentityFile "` + key + `"
  IdentitiesOnly yes
  # The portal's TLS and the runner's link already prove the Box, so ssh keeps no host key for it.
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  LogLevel ERROR
` + sshEnd + "\n"
}

// withBlock puts block in place of the one between the markers in conf, or after conf's last line when it has none.
func withBlock(conf, block string) string {
	if i := markerAt(conf, sshBegin); i >= 0 {
		if j := markerAt(conf[i:], sshEnd); j >= 0 {
			end := i + j + len(sshEnd)
			if strings.HasPrefix(conf[end:], "\n") {
				end++
			}
			return conf[:i] + block + conf[end:]
		}
	}
	if conf != "" && !strings.HasSuffix(conf, "\n") {
		conf += "\n"
	}
	return conf + block
}

// markerAt is where the line that is marker starts in s, or -1.
func markerAt(s, marker string) int {
	for at := 0; at < len(s); {
		line, _, _ := strings.Cut(s[at:], "\n")
		if strings.TrimRight(line, "\r") == marker {
			return at
		}
		at += len(line) + 1
	}
	return -1
}

// makeSSHKey makes an ed25519 pair at path and path.pub, the private half for this person alone, unless one is there.
func makeSSHKey(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("make the ssh key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "moor")
	if err != nil {
		return fmt.Errorf("make the ssh key: %w", err)
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return fmt.Errorf("make the ssh key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("make the ssh key: %w", err)
	}
	if err := os.WriteFile(path+".pub", ssh.MarshalAuthorizedKey(sp), 0o644); err != nil {
		return fmt.Errorf("make the ssh key: %w", err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return fmt.Errorf("make the ssh key: %w", err)
	}
	return nil
}

// sshStdio is ssh's ProxyCommand: it carries the connection on its input and output to the Box name gives, through
// the portal as the signed-in person, sending the public half of the person's key.
func sshStdio(ctx context.Context, args []string, env Env) error {
	fs := flag.NewFlagSet("ssh", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	stdio := fs.Bool("stdio", false, "carry one connection on standard input and output, as ssh's ProxyCommand")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("ssh: %w", err)
	}
	if !*stdio || fs.NArg() != 1 {
		return errors.New("moor ssh --stdio NAME is the ProxyCommand moor ssh-config writes: run moor ssh-config, then ssh t<task>.moor")
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	pub, signer, err := sshKeys(env)
	if err != nil {
		return err
	}
	h := http.Header{}
	s.authorize(h)
	u := s.Portal + "/api/ssh/" + url.PathEscape(fs.Arg(0)) + "?" + url.Values{"key": {pub}, "resume": {"1"}}.Encode()
	dial := func(ctx context.Context, limit time.Duration) (wsConn, *http.Response, error) {
		c, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: h, HTTPClient: &http.Client{Timeout: limit}})
		if err != nil {
			return wsConn{}, resp, fmt.Errorf("dial: %w", err)
		}
		c.SetReadLimit(1 << 20)
		// A signal ends ctx, and the session still has its goodbye to send then.
		return wsConn{websocket.NetConn(context.WithoutCancel(ctx), c, websocket.MessageBinary), c}, resp, nil
	}
	// ssh hangs up on its ProxyCommand with SIGHUP on every exit, and a write to ssh after that must not kill moor first.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	signal.Ignore(syscall.SIGPIPE)
	err = carrier{env: env, box: fs.Arg(0), dial: dial, signer: signer, wait: sshWait, now: time.Now, bye: sshBye}.run(ctx)
	if ctx.Err() != nil {
		return nil //nolint:nilerr // a hang-up is how ssh ends this, whatever it cut short
	}
	return err
}

// wsConn ends its websocket at once on Close, as a cut transport needs no close handshake; Conn.Close closes it
// with one.
type wsConn struct {
	net.Conn
	c *websocket.Conn
}

func (w wsConn) Close() error {
	if err := w.c.CloseNow(); err != nil {
		return fmt.Errorf("close the websocket: %w", err)
	}
	return nil
}

// sshKeys is the person's public key as the portal takes it, and their private key to sign with.
func sshKeys(env Env) (string, ssh.Signer, error) {
	pub, err := os.ReadFile(env.sshKey() + ".pub")
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, errNoSSHKey
	}
	if err != nil {
		return "", nil, fmt.Errorf("read the ssh key: %w", err)
	}
	f := strings.Fields(string(pub))
	if len(f) < 2 {
		return "", nil, errNoSSHKey
	}
	priv, err := os.ReadFile(env.sshKey())
	if err != nil {
		return "", nil, fmt.Errorf("read the ssh key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(priv)
	if err != nil {
		return "", nil, fmt.Errorf("read the ssh key: %w", err)
	}
	return f[0] + " " + f[1], signer, nil
}

// sshRefusal is the portal's one line for a connection it refused, or why the portal could not be reached.
func sshRefusal(resp *http.Response, err error) error {
	if resp == nil {
		return fmt.Errorf("reach the portal: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errSignedOut
	}
	b, _ := io.ReadAll(resp.Body)
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if line == "" {
		line = "the portal answered " + resp.Status
	}
	return errors.New(line)
}
