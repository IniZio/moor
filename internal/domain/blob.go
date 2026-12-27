package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

// BlobSum is the sha256 of a blob's bytes.
type BlobSum [sha256.Size]byte

func (s BlobSum) String() string { return hex.EncodeToString(s[:]) }

// MarshalText writes the sum as lowercase hex, as sha256sum prints it.
func (s BlobSum) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

func (s *BlobSum) UnmarshalText(text []byte) error {
	if hex.DecodedLen(len(text)) != sha256.Size {
		return fmt.Errorf("a sha256 is %d hex digits, not %d", 2*sha256.Size, len(text))
	}
	if _, err := hex.Decode(s[:], text); err != nil {
		return fmt.Errorf("a sha256 is hex: %w", err)
	}
	return nil
}

// BlobInfo is what a store says about a blob it holds. Sum is the sha256 the store holds for it, nil when the store
// reports none.
type BlobInfo struct {
	Size        int64
	Sum         *BlobSum
	ContentType string
}

// BlobUpload is how another process reaches one blob: PUT exactly the bytes to URL with Header, which the store refuses
// when their size or sha256 differs from the declared ones, or, from PresignGet, GET them.
type BlobUpload struct {
	URL    string
	Header map[string]string
}

// BlobRange is a part of a blob: Length bytes from Offset, or from Offset to the end when Length is zero or less.
// The zero value is the whole blob.
type BlobRange struct {
	Offset, Length int64
}

// BlobStore keeps blobs under keys its caller chooses. The key leaves the portal inside a presigned URL, but the
// store's credentials never do.
type BlobStore interface {
	// Get reads part of a blob. It fails with ErrBlobAbsent when key holds none.
	Get(ctx context.Context, key string, part BlobRange) (io.ReadCloser, error)
	// Head says what the store holds under key. It fails with ErrBlobAbsent when key holds no blob.
	Head(ctx context.Context, key string) (BlobInfo, error)
	// Delete removes a blob. Removing one that is absent is not an error.
	Delete(ctx context.Context, key string) error
	// List names the blobs whose key starts with prefix and sorts after the key after (all of them when after is empty),
	// in key order, at most limit of them and never more than MaxBlobPage. Keys come back as Put and Get take them. It
	// reads nothing outside prefix: a caller that lists one folder cannot name a key of another.
	List(ctx context.Context, prefix, after string, limit int) (BlobPage, error)
	// PresignPut lets another process PUT size bytes that hash to sum under key until expiry passes.
	PresignPut(ctx context.Context, key string, size int64, sum BlobSum, expiry time.Duration) (BlobUpload, error)
	// PresignGet lets another process GET the blob under key, and no other, until expiry passes.
	PresignGet(ctx context.Context, key string, expiry time.Duration) (BlobUpload, error)
}

// BlobPage is one page of a listing, in key order. More is true when keys follow it.
type BlobPage struct {
	Entries []BlobEntry
	More    bool
}

// MaxBlobPage is the most keys one List call returns, the most an S3 listing gives.
const MaxBlobPage = 1000

// BlobsAtOnce bounds the blobs one call asks the store about side by side. It stays under the 10 idle connections the
// S3 client keeps, so a connection is used again rather than dialled anew.
const BlobsAtOnce = 8

var (
	// ErrBlobAbsent is a read of a key that holds no blob.
	ErrBlobAbsent = errors.New("there is no blob under that key")
	// ErrNoBlobStore is any call on NoBlobs: the portal has no blob store configured.
	ErrNoBlobStore = errors.New("this portal has no blob store")
)

// NoBlobs is the store of a portal with none configured. Every call fails with ErrNoBlobStore.
type NoBlobs struct{}

func (NoBlobs) Get(context.Context, string, BlobRange) (io.ReadCloser, error) {
	return nil, ErrNoBlobStore
}

func (NoBlobs) Head(context.Context, string) (BlobInfo, error) { return BlobInfo{}, ErrNoBlobStore }

func (NoBlobs) Delete(context.Context, string) error { return ErrNoBlobStore }

func (NoBlobs) List(context.Context, string, string, int) (BlobPage, error) {
	return BlobPage{}, ErrNoBlobStore
}

func (NoBlobs) PresignPut(context.Context, string, int64, BlobSum, time.Duration) (BlobUpload, error) {
	return BlobUpload{}, ErrNoBlobStore
}

func (NoBlobs) PresignGet(context.Context, string, time.Duration) (BlobUpload, error) {
	return BlobUpload{}, ErrNoBlobStore
}
