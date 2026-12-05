package domain

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"time"
)

// BlobSum is the sha256 of a blob's bytes.
type BlobSum [sha256.Size]byte

// BlobInfo is what a store says about a blob it holds.
type BlobInfo struct {
	Size int64
}

// BlobUpload is how another process stores one blob: PUT exactly the bytes to URL with Header. The store refuses a PUT
// whose size or sha256 differs from the declared ones.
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
	// Put stores size bytes of body under key. It fails with ErrBlobMismatch, and leaves no blob under key, when the
	// bytes are not size long or do not hash to sum.
	Put(ctx context.Context, key string, body io.Reader, size int64, sum BlobSum) error
	// Get reads part of a blob. It fails with ErrBlobAbsent when key holds none.
	Get(ctx context.Context, key string, part BlobRange) (io.ReadCloser, error)
	// Head fails with ErrBlobAbsent when key holds no blob.
	Head(ctx context.Context, key string) (BlobInfo, error)
	// Delete removes a blob. Removing one that is absent is not an error.
	Delete(ctx context.Context, key string) error
	// PresignPut lets another process PUT size bytes that hash to sum under key until expiry passes.
	PresignPut(ctx context.Context, key string, size int64, sum BlobSum, expiry time.Duration) (BlobUpload, error)
}

var (
	// ErrBlobAbsent is a read of a key that holds no blob.
	ErrBlobAbsent = errors.New("there is no blob under that key")
	// ErrBlobMismatch is bytes that are not the size or the sha256 they were declared to be.
	ErrBlobMismatch = errors.New("the blob's bytes are not the declared size and sha256")
	// ErrNoBlobStore is any call on NoBlobs: the portal has no blob store configured.
	ErrNoBlobStore = errors.New("this portal has no blob store")
)

// NoBlobs is the store of a portal with none configured. Every call fails with ErrNoBlobStore.
type NoBlobs struct{}

func (NoBlobs) Put(context.Context, string, io.Reader, int64, BlobSum) error { return ErrNoBlobStore }

func (NoBlobs) Get(context.Context, string, BlobRange) (io.ReadCloser, error) {
	return nil, ErrNoBlobStore
}

func (NoBlobs) Head(context.Context, string) (BlobInfo, error) { return BlobInfo{}, ErrNoBlobStore }

func (NoBlobs) Delete(context.Context, string) error { return ErrNoBlobStore }

func (NoBlobs) PresignPut(context.Context, string, int64, BlobSum, time.Duration) (BlobUpload, error) {
	return BlobUpload{}, ErrNoBlobStore
}
