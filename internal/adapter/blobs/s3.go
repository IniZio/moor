package blobs

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Config says where the bucket is and how to sign in to it. Prefix, when set, starts every key.
type Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	Prefix    string
}

// Set is whether any field is filled in, which is how a portal tells that its operator wants a store.
func (c Config) Set() bool { return c != Config{} }

const defaultRegion = "us-east-1"

// putExpiry is how long the URL of a Put, used at once, stays good.
const putExpiry = 15 * time.Minute

// Store is a bucket behind the S3 API, reached by path-style URLs.
type Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	http    *http.Client
	bucket  string
	prefix  string
}

var _ domain.BlobStore = (*Store)(nil)

// New checks cfg and makes the client. It does not reach the bucket.
func New(cfg Config) (*Store, error) {
	for name, v := range map[string]string{"endpoint": cfg.Endpoint, "bucket": cfg.Bucket, "access key": cfg.AccessKey, "secret key": cfg.SecretKey} {
		if v == "" {
			return nil, fmt.Errorf("blob store: the %s is required", name)
		}
	}
	if u, err := url.Parse(cfg.Endpoint); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("blob store: the endpoint must be an http or https address, such as http://rustfs:9000")
	}
	client := s3.New(s3.Options{
		Region:       cmpDefault(cfg.Region, defaultRegion),
		BaseEndpoint: aws.String(cfg.Endpoint),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
	})
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &Store{client: client, presign: s3.NewPresignClient(client), http: &http.Client{}, bucket: cfg.Bucket, prefix: prefix}, nil
}

func cmpDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func (s *Store) key(k string) *string { return aws.String(s.prefix + k) }

// Put streams body to the store through a presigned PUT, which carries no payload hash of its own, so a body it
// cannot rewind still goes over plain http. The body is checked as it goes and its last byte is held back until the
// whole of it is known to be size bytes hashing to sum, so a store that ignores the signed checksum never gets a
// complete wrong blob: the request fails short and nothing is kept. A store that checks it refuses on its own.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64, sum domain.BlobSum) error {
	up, err := s.PresignPut(ctx, key, size, sum, putExpiry)
	if err != nil {
		return err
	}
	sent := &checked{r: body, h: sha256.New(), size: size, sum: sum}
	var payload io.Reader = sent
	if size == 0 {
		if _, err := sent.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			return fmt.Errorf("blob store: put %s: %w", key, err)
		}
		payload = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, up.URL, payload)
	if err != nil {
		return fmt.Errorf("blob store: %w", err)
	}
	req.ContentLength = size
	for k, v := range up.Header {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if failed := sent.failure(); failed != nil {
		return fmt.Errorf("blob store: put %s: %w", key, failed)
	}
	if err != nil {
		return fmt.Errorf("blob store: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return domain.ErrBlobMismatch
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("blob store: put %s: %s", key, resp.Status)
	}
	return nil
}

// checked is the body of a Put. It hashes what the transport reads and holds the last byte back until the source has
// ended at size bytes with the right hash. The transport may keep reading it after the request has an answer.
type checked struct {
	r    io.Reader
	size int64
	sum  domain.BlobSum

	mu     sync.Mutex
	h      hash.Hash
	n      int64
	failed error
}

func (c *checked) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed != nil {
		return 0, c.failed
	}
	n, err := c.read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		c.failed = err
	}
	return n, err
}

func (c *checked) read(p []byte) (int, error) {
	last := c.size - c.n
	switch {
	case len(p) == 0:
		return 0, nil
	case last > 1:
		n, err := c.r.Read(p[:min(int64(len(p)), last-1)])
		c.h.Write(p[:n])
		c.n += int64(n)
		if errors.Is(err, io.EOF) {
			return n, domain.ErrBlobMismatch
		}
		return n, fromSource(err)
	case last < 1 && c.n > 0:
		return 0, io.EOF
	}
	return c.finish(p)
}

// finish reads the last byte, if size is not zero, and what follows it. The byte goes out only when the source ends
// there and the hash is the declared one.
func (c *checked) finish(p []byte) (int, error) {
	var one [1]byte
	got, err := io.ReadFull(c.r, one[:])
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, fromSource(err)
	}
	c.h.Write(one[:got])
	c.n += int64(got)
	if c.n != c.size {
		return 0, domain.ErrBlobMismatch
	}
	if _, err := io.ReadFull(c.r, one[:]); err == nil {
		return 0, domain.ErrBlobMismatch
	} else if !errors.Is(err, io.EOF) {
		return 0, fromSource(err)
	}
	if [sha256.Size]byte(c.h.Sum(nil)) != c.sum {
		return 0, domain.ErrBlobMismatch
	}
	if got == 0 {
		return 0, io.EOF
	}
	p[0] = one[0]
	return 1, nil
}

func fromSource(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("reading the blob: %w", err)
}

func (c *checked) failure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failed
}

func (s *Store) Get(ctx context.Context, key string, part domain.BlobRange) (io.ReadCloser, error) {
	in := &s3.GetObjectInput{Bucket: &s.bucket, Key: s.key(key)}
	switch {
	case part.Length > 0:
		in.Range = aws.String(fmt.Sprintf("bytes=%d-%d", part.Offset, part.Offset+part.Length-1))
	case part.Offset > 0:
		in.Range = aws.String(fmt.Sprintf("bytes=%d-", part.Offset))
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		return nil, s.fail("get", key, err)
	}
	return out.Body, nil
}

func (s *Store) Head(ctx context.Context, key string) (domain.BlobInfo, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: s.key(key)})
	if err != nil {
		return domain.BlobInfo{}, s.fail("head", key, err)
	}
	return domain.BlobInfo{Size: aws.ToInt64(out.ContentLength)}, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: s.key(key)}); err != nil {
		return s.fail("delete", key, err)
	}
	return nil
}

// PresignPut signs the size and the sha256 into the request, so the uploader must send the headers in the result and
// the store holds it to them.
func (s *Store) PresignPut(ctx context.Context, key string, size int64, sum domain.BlobSum, expiry time.Duration) (domain.BlobUpload, error) {
	req, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:         &s.bucket,
		Key:            s.key(key),
		ContentLength:  aws.Int64(size),
		ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(sum[:])),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return domain.BlobUpload{}, s.fail("presign", key, err)
	}
	header := map[string]string{}
	for k, v := range req.SignedHeader {
		if k != "Host" && k != "Content-Length" && len(v) > 0 {
			header[k] = v[0]
		}
	}
	return domain.BlobUpload{URL: req.URL, Header: header}, nil
}

// fail names a store error for a caller: a missing blob is ErrBlobAbsent, and nothing else leaks the bucket's name.
func (s *Store) fail(op, key string, err error) error {
	var re *awshttp.ResponseError
	if errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound {
		return fmt.Errorf("%w: %s", domain.ErrBlobAbsent, key)
	}
	return fmt.Errorf("blob store: %s %s: %w", op, key, err)
}
