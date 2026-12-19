package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// S3Config configures one S3-compatible bucket (AWS S3, Cloudflare R2, Tencent COS, SeaweedFS ...).
type S3Config struct {
	Endpoint       string // empty = AWS S3
	Region         string
	Bucket         string
	Prefix         string // optional key prefix inside the bucket, without leading or trailing slash
	AccessKeyID    string
	SecretKey      string
	ForcePathStyle bool
}

// NormalizeEndpoint drops the bucket from a virtual-host style endpoint. Provider consoles
// (e.g. Tencent COS) show the bucket's own domain, https://<bucket>.cos.<region>.myqcloud.com,
// which owners paste as the endpoint; the SDK would then prefix the bucket a second time.
func NormalizeEndpoint(endpoint, bucket string) string {
	u, err := url.Parse(endpoint)
	if err != nil || bucket == "" {
		return endpoint
	}
	if h := strings.ToLower(u.Host); strings.HasPrefix(h, strings.ToLower(bucket)+".") {
		u.Host = u.Host[len(bucket)+1:]
		return strings.TrimRight(u.String(), "/")
	}
	return endpoint
}

// Validate checks the required fields.
func (c S3Config) Validate() error {
	if strings.TrimSpace(c.Bucket) == "" {
		return errors.New("bucket is required")
	}
	if strings.TrimSpace(c.Region) == "" {
		return errors.New("region is required")
	}
	if c.AccessKeyID == "" || c.SecretKey == "" {
		return errors.New("access key and secret key are required")
	}
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("endpoint must be an absolute http(s) URL")
		}
	}
	return nil
}

// Presigner is implemented by stores that can hand out direct, time-limited download URLs.
type Presigner interface {
	// PresignGet returns a URL that downloads key with the given response headers until ttl elapses.
	PresignGet(ctx context.Context, key, contentType, disposition string, ttl time.Duration) (string, error)
	// Origin is the scheme://host that presigned URLs point at (for the Content-Security-Policy).
	Origin() string
}

// S3 stores objects in one bucket.
type S3 struct {
	cfg    S3Config
	client *s3.Client
	pre    *s3.PresignClient
	origin string
}

// NewS3 builds a client; it does not contact the server (use Ping).
func NewS3(cfg S3Config) (*S3, error) {
	cfg.Prefix = strings.Trim(cfg.Prefix, "/")
	cfg.Endpoint = strings.TrimRight(cfg.Endpoint, "/")
	cfg.Endpoint = NormalizeEndpoint(cfg.Endpoint, cfg.Bucket)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	opts := s3.Options{
		Region:       cfg.Region,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretKey, ""),
		UsePathStyle: cfg.ForcePathStyle,
		HTTPClient:   &http.Client{Timeout: 5 * time.Minute},
		// Many S3-compatible services reject the newer default checksum headers.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if cfg.Endpoint != "" {
		opts.BaseEndpoint = aws.String(cfg.Endpoint)
	}
	c := s3.New(opts)
	st := &S3{cfg: cfg, client: c, pre: s3.NewPresignClient(c)}
	// Derive the origin from a real presigned URL so it matches path-style and virtual-host style alike.
	u, err := st.PresignGet(context.Background(), "origin-probe", "", "", time.Minute)
	if err != nil {
		return nil, err
	}
	pu, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	st.origin = pu.Scheme + "://" + pu.Host
	return st, nil
}

// Driver implements ObjectStore.
func (s *S3) Driver() string { return "s3" }

// Origin implements Presigner.
func (s *S3) Origin() string { return s.origin }

func (s *S3) key(k string) (string, error) {
	if k == "" || strings.Contains(k, "..") || strings.HasPrefix(k, "/") {
		return "", errors.New("invalid storage key")
	}
	if s.cfg.Prefix != "" {
		return s.cfg.Prefix + "/" + k, nil
	}
	return k, nil
}

// Put spools r to a temporary file first, so the upload has a known length and can be
// retried by the SDK; uploads are bounded by UPLOAD_MAX_MB.
func (s *S3) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	k, err := s.key(key)
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp("", "s3-upload-*")
	if err != nil {
		return 0, err
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	n, err := io.Copy(tmp, r)
	if err != nil {
		return 0, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k), Body: tmp, ContentLength: aws.Int64(n)})
	if err != nil {
		return 0, fmt.Errorf("s3 put: %w", err)
	}
	return n, nil
}

func isNotFound(err error) bool {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		switch ae.ErrorCode() {
		case "NoSuchKey", "NotFound", "404":
			return true
		}
	}
	return false
}

// Open implements ObjectStore. The returned object reads lazily with ranged GETs, so
// http.ServeContent can seek for Range requests without downloading the whole object.
func (s *S3) Open(ctx context.Context, key string) (Object, error) {
	k, err := s.key(key)
	if err != nil {
		return nil, err
	}
	h, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k)})
	if err != nil {
		if isNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("s3 head: %w", err)
	}
	return &s3Obj{ctx: ctx, s: s, key: k, size: aws.ToInt64(h.ContentLength)}, nil
}

type s3Obj struct {
	ctx  context.Context
	s    *S3
	key  string
	size int64
	off  int64
	body io.ReadCloser
}

func (o *s3Obj) Size() int64 { return o.size }

func (o *s3Obj) Read(p []byte) (int, error) {
	if o.off >= o.size {
		return 0, io.EOF
	}
	if o.body == nil {
		out, err := o.s.client.GetObject(o.ctx, &s3.GetObjectInput{Bucket: aws.String(o.s.cfg.Bucket), Key: aws.String(o.key),
			Range: aws.String(fmt.Sprintf("bytes=%d-", o.off))})
		if err != nil {
			return 0, fmt.Errorf("s3 get: %w", err)
		}
		o.body = out.Body
	}
	n, err := o.body.Read(p)
	o.off += int64(n)
	if errors.Is(err, io.EOF) && o.off < o.size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (o *s3Obj) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = o.off + offset
	case io.SeekEnd:
		abs = o.size + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if abs < 0 {
		return 0, errors.New("negative position")
	}
	if abs != o.off && o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
	o.off = abs
	return abs, nil
}

func (o *s3Obj) Close() error {
	if o.body != nil {
		return o.body.Close()
	}
	return nil
}

// Delete implements ObjectStore; S3 treats missing keys as success.
func (s *S3) Delete(ctx context.Context, key string) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	_, err = s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k)})
	return err
}

// pingKey never exists; asking for it shows whether these credentials can reach objects.
const pingKey = ".ping-not-a-file"

// Ping checks the bucket is reachable with these credentials. Keys limited to object
// actions (common for Tencent COS sub-accounts) get 403 on HeadBucket while uploads work,
// so a refused HeadBucket falls back to HeadObject on a missing key: "not found" means
// the bucket answered and the credentials are accepted. Wrong credentials still fail.
func (s *S3) Ping(ctx context.Context) error {
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.cfg.Bucket)})
	if err == nil || !isForbidden(err) {
		return err
	}
	if _, oerr := s.Open(ctx, pingKey); oerr == nil || errors.Is(oerr, ErrNotFound) {
		return nil
	}
	return err
}

func isForbidden(err error) bool {
	var re interface{ HTTPStatusCode() int }
	return errors.As(err, &re) && re.HTTPStatusCode() == http.StatusForbidden
}

// PresignGet implements Presigner.
func (s *S3) PresignGet(ctx context.Context, key, contentType, disposition string, ttl time.Duration) (string, error) {
	k, err := s.key(key)
	if err != nil {
		return "", err
	}
	in := &s3.GetObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k)}
	if contentType != "" {
		in.ResponseContentType = aws.String(contentType)
	}
	if disposition != "" {
		in.ResponseContentDisposition = aws.String(disposition)
	}
	req, err := s.pre.PresignGetObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

// Probe writes, reads back and deletes a small object: the check run before a
// configuration is saved or activated.
func Probe(ctx context.Context, st ObjectStore) error {
	key := fmt.Sprintf("_probe/%d", time.Now().UnixNano())
	const body = "storage probe"
	if _, err := st.Put(ctx, key, strings.NewReader(body)); err != nil {
		return fmt.Errorf("write failed: %w", err)
	}
	defer func() { _ = st.Delete(context.WithoutCancel(ctx), key) }()
	o, err := st.Open(ctx, key)
	if err != nil {
		return fmt.Errorf("read failed: %w", err)
	}
	b, err := io.ReadAll(o)
	_ = o.Close()
	if err != nil || string(b) != body {
		return fmt.Errorf("read back failed: %v", err)
	}
	if err := st.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete failed: %w", err)
	}
	return nil
}
