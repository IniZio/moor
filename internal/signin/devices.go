package signin

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode"

	"github.com/IniZio/moor/internal/domain"
)

const (
	deviceLife = 10 * time.Minute
	devicePoll = 2 * time.Second
	// userCodeLetters has no vowels, so a code spells no word, and no letter that reads as a digit.
	userCodeLetters = "BCDFGHJKLMNPQRSTVWXZ"
)

type DeviceStore interface {
	AddDeviceSignIn(ctx context.Context, d domain.DeviceSignIn) error
	DeviceSignIn(ctx context.Context, userCode string, now time.Time) (domain.DeviceSignIn, error)
	DecideDeviceSignIn(ctx context.Context, userCode string, now time.Time, d domain.DeviceDecision, by domain.Person) error
	TakeDeviceSignIn(ctx context.Context, hash []byte, now time.Time) (domain.DeviceSignIn, error)
}

// Approvals is a command line's sign-in that a signed-in person approves on the portal, for a sign-in with no device
// flow of its own. The command gets the session open gives the person, marked as an approval's.
type Approvals struct {
	store  DeviceStore
	verify string
	now    func() time.Time
	open   func(domain.Person) (string, error)
}

func NewApprovals(store DeviceStore, verifyURL string, now func() time.Time, open func(domain.Person) (string, error)) *Approvals {
	return &Approvals{store: store, verify: verifyURL, now: now, open: open}
}

func (a *Approvals) ApprovalStart(ctx context.Context, name string) (domain.Device, error) {
	code, err := userCode()
	if err != nil {
		return domain.Device{}, err
	}
	device, now := random(), a.now()
	d := domain.DeviceSignIn{UserCode: code, DeviceHash: hash(device), Name: name, Started: now, Expires: now.Add(deviceLife)}
	if err := a.store.AddDeviceSignIn(ctx, d); err != nil {
		return domain.Device{}, fmt.Errorf("start a device sign-in: %w", err)
	}
	return domain.Device{
		Code: device, UserCode: d.ShownCode(), VerifyURL: a.verify, VerifyComplete: a.verify + "?code=" + d.ShownCode(),
		Interval: devicePoll, ExpiresIn: deviceLife,
	}, nil
}

func (a *Approvals) ApprovalAsk(ctx context.Context, typed string) (domain.DeviceSignIn, error) {
	d, err := a.store.DeviceSignIn(ctx, typedCode(typed), a.now())
	if err != nil {
		return d, fmt.Errorf("read a device sign-in: %w", err)
	}
	return d, nil
}

func (a *Approvals) ApprovalDecide(ctx context.Context, typed string, by domain.Person, approve bool) error {
	d := domain.DeviceRefused
	if approve {
		d = domain.DeviceApproved
	}
	if err := a.store.DecideDeviceSignIn(ctx, typedCode(typed), a.now(), d, by); err != nil {
		return fmt.Errorf("decide a device sign-in: %w", err)
	}
	return nil
}

// ApprovalFinish polls the sign-in of the device code once. Approved, it gives the person's new session and their
// name, one time only. Unknown or past its time it is refused as the forge refuses an expired code.
func (a *Approvals) ApprovalFinish(ctx context.Context, device string) (string, string, error) {
	d, err := a.store.TakeDeviceSignIn(ctx, hash(device), a.now())
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return "", "", fmt.Errorf("%w: the device code is unknown or past its time", domain.ErrTokenRefused)
	case err != nil:
		return "", "", fmt.Errorf("poll a device sign-in: %w", err)
	case d.Decision == domain.DevicePending:
		return "", "", domain.ErrDevicePending
	case d.Decision == domain.DeviceRefused:
		return "", "", domain.ErrDeviceRefused
	}
	session, err := a.open(d.Person)
	return session, string(d.Person), err
}

func userCode() (string, error) {
	var b strings.Builder
	for range 8 {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(userCodeLetters))))
		if err != nil {
			return "", fmt.Errorf("make a user code: %w", err)
		}
		b.WriteByte(userCodeLetters[n.Int64()])
	}
	return b.String(), nil
}

// typedCode is the code as stored: the letters a person typed, in capitals, without the dash or spaces.
func typedCode(typed string) string {
	return strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, typed)
}
