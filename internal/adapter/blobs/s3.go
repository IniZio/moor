package blobs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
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
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: s.key(key), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil {
		return domain.BlobInfo{}, s.fail("head", key, err)
	}
	info := domain.BlobInfo{Size: aws.ToInt64(out.ContentLength), ContentType: aws.ToString(out.ContentType)}
	if raw, err := base64.StdEncoding.DecodeString(aws.ToString(out.ChecksumSHA256)); err == nil && len(raw) == len(domain.BlobSum{}) {
		sum := domain.BlobSum(raw)
		info.Sum = &sum
	}
	return info, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: s.key(key)}); err != nil {
		return s.fail("delete", key, err)
	}
	return nil
}

// List names the keys under prefix after the key after, at most limit of them, as ListObjectsV2 gives them: in key
// order, the store's own prefix left off. A limit under 1 lists nothing.
func (s *Store) List(ctx context.Context, prefix, after string, limit int) (domain.BlobPage, error) {
	if limit < 1 {
		return domain.BlobPage{}, nil
	}
	in := &s3.ListObjectsV2Input{Bucket: &s.bucket, Prefix: s.key(prefix), MaxKeys: aws.Int32(int32(min(limit, domain.MaxBlobPage)))}
	if after != "" {
		in.StartAfter = s.key(after)
	}
	out, err := s.client.ListObjectsV2(ctx, in)
	if err != nil {
		return domain.BlobPage{}, s.fail("list", prefix, err)
	}
	page := domain.BlobPage{Entries: make([]domain.BlobEntry, 0, len(out.Contents)), More: aws.ToBool(out.IsTruncated)}
	for _, o := range out.Contents {
		page.Entries = append(page.Entries, domain.BlobEntry{
			Key: strings.TrimPrefix(aws.ToString(o.Key), s.prefix), Size: aws.ToInt64(o.Size), Modified: aws.ToTime(o.LastModified),
		})
	}
	return page, nil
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

// PresignGet signs a GET of the blob under key: the key is in the signature, so the address reads no other blob.
func (s *Store) PresignGet(ctx context.Context, key string, expiry time.Duration) (domain.BlobUpload, error) {
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: s.key(key)}, s3.WithPresignExpires(expiry))
	if err != nil {
		return domain.BlobUpload{}, s.fail("presign", key, err)
	}
	header := map[string]string{}
	for k, v := range req.SignedHeader {
		if k != "Host" && len(v) > 0 {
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
