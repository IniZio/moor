package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The relay in a Box is $HOME/.moor/ssh-relay-<id>, with id the start of its sha256, and its socket is beside it under
// the same id, so a new relay starts a daemon of its own and the old one keeps its sessions.
const (
	// relayAttach joins the exec's pipes to relay $2, and exits relayMissing when the Box does not have it.
	relayAttach = sshKeyAdd + `r=$HOME/.moor/ssh-relay-$2; [ -x "$r" ] || exit 44
exec "$r" attach -socket "$r.sock"`
	relayMissing = 44
	// relayCopy writes relay $1 from its input under a name of its own, and renames it once it is whole, so copies made
	// at once each leave a good one.
	relayCopy = `umask 077; mkdir -p "$HOME/.moor" || exit 1
r=$HOME/.moor/ssh-relay-$1; n=$r.$$.new
cat >"$n" && sha256sum "$n" | grep -q "^$1" && chmod 700 "$n" && mv -f "$n" "$r" && exit 0
rm -f "$n"; exit 1`
)

// relayWait bounds the relay's first bytes, past the 5 s attach gives a new daemon, and relayCopyWait its copy.
const (
	relayWait     = 10 * time.Second
	relayCopyWait = time.Minute
)

var (
	errNoRelay      = errors.New("this runner was built without ssh-relay")
	errRelayMissing = errors.New("the Box has no such relay")
)

// sshRelay joins a stream to the relay in container box, copying the relay in first when it is missing, and returns
// once the relay has spoken. On an error nothing was sent to it, so the caller may join the SSH server instead.
func (d *Docker) sshRelay(ctx context.Context, box, key string) (*sshExec, error) {
	if len(d.cfg.SSHRelay) == 0 {
		return nil, errNoRelay
	}
	sum := sha256.Sum256(d.cfg.SSHRelay)
	id := hex.EncodeToString(sum[:6])
	s, err := d.attachRelay(ctx, box, key, id)
	if !errors.Is(err, errRelayMissing) {
		return s, err
	}
	if err := d.copyRelay(ctx, box, id); err != nil {
		return nil, err
	}
	return d.attachRelay(ctx, box, key, id)
}

func (d *Docker) copyRelay(ctx context.Context, box, id string) error {
	ctx, cancel := context.WithTimeout(ctx, relayCopyWait)
	defer cancel()
	cmd := d.command(ctx, "exec", "-i", box, "sh", "-c", relayCopy, "sh", id)
	cmd.Stdin = bytes.NewReader(d.cfg.SSHRelay)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("copy the ssh relay in: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

func (d *Docker) attachRelay(ctx context.Context, box, key, id string) (*sshExec, error) {
	cmd := d.command(ctx, "exec", "-i", box, "sh", "-c", relayAttach, "sh", key, id)
	var stderr capped
	cmd.Stderr = &stderr
	s, err := startSSH(cmd)
	if err != nil {
		return nil, err
	}
	out := bufio.NewReader(s.out)
	s.out = out
	silent := time.AfterFunc(relayWait, func() { _ = cmd.Process.Kill() })
	_, err = out.Peek(1)
	if err == nil && silent.Stop() {
		return s, nil
	}
	_ = s.in.Close()
	ended := cmd.Wait()
	silent.Stop()
	_ = s.Close()
	if cmd.ProcessState.ExitCode() == relayMissing {
		return nil, errRelayMissing
	}
	return nil, fmt.Errorf("the ssh relay said nothing: %w: %s", errors.Join(err, ended), strings.TrimSpace(stderr.String()))
}
