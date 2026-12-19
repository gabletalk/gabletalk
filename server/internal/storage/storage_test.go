package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// suite is the contract every ObjectStore driver must satisfy.
func suite(t *testing.T, st ObjectStore) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("0123456789"), 1000)
	if _, err := st.Put(ctx, "../escape", bytes.NewReader(data)); err == nil {
		t.Fatal("path traversal accepted")
	}
	n, err := st.Put(ctx, "ab/obj1", bytes.NewReader(data))
	if err != nil || n != int64(len(data)) {
		t.Fatalf("put: %d %v", n, err)
	}
	o, err := st.Open(ctx, "ab/obj1")
	if err != nil {
		t.Fatal(err)
	}
	if o.Size() != int64(len(data)) {
		t.Fatalf("size %d", o.Size())
	}
	if _, err := o.Seek(5000, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 10)
	if _, err := io.ReadFull(o, buf); err != nil || string(buf) != "0123456789" {
		t.Fatalf("ranged read: %q %v", buf, err)
	}
	if _, err := o.Seek(-3, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if rest, err := io.ReadAll(o); err != nil || string(rest) != "789" {
		t.Fatalf("tail: %q %v", rest, err)
	}
	_ = o.Close()
	if err := st.Delete(ctx, "ab/obj1"); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, "ab/obj1"); err != nil {
		t.Fatalf("deleting a missing object must succeed: %v", err)
	}
	if _, err := st.Open(ctx, "ab/obj1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open deleted: %v", err)
	}
	if err := st.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Probe(ctx, st); err != nil {
		t.Fatal(err)
	}
}

func TestLocalContract(t *testing.T) {
	st, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	suite(t, st)
}

func TestS3Contract(t *testing.T) {
	ep := os.Getenv("TEST_S3_ENDPOINT")
	if ep == "" {
		t.Skip("TEST_S3_ENDPOINT is not set")
	}
	bucket := "contract-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	req, _ := http.NewRequest("PUT", ep+"/"+bucket, nil)
	if res, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		_ = res.Body.Close()
	}
	st, err := NewS3(S3Config{Endpoint: ep, Region: "us-east-1", Bucket: bucket, Prefix: "p", AccessKeyID: "any", SecretKey: "any", ForcePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Origin() != ep {
		t.Fatalf("origin %q", st.Origin())
	}
	suite(t, st)
	// Presigned URLs carry the response headers and work without credentials.
	if _, err := st.Put(context.Background(), "x/y", strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	u, err := st.PresignGet(context.Background(), "x/y", "text/plain", `attachment; filename="y.txt"`, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || string(b) != "hello" {
		t.Fatalf("presigned get: %d %q", res.StatusCode, b)
	}
}

func TestBrokenStore(t *testing.T) {
	st := Broken("s3", ErrUnavailable)
	if _, err := st.Open(context.Background(), "k"); !errors.Is(err, ErrUnavailable) || BrokenErr(st) == nil {
		t.Fatal("broken store must fail")
	}
}

func TestNormalizeEndpoint(t *testing.T) {
	for _, c := range [][3]string{
		{"https://example-bucket-1250000000.cos.ap-example.myqcloud.com", "example-bucket-1250000000", "https://cos.ap-example.myqcloud.com"},
		{"https://cos.ap-example.myqcloud.com", "example-bucket-1250000000", "https://cos.ap-example.myqcloud.com"},
		{"http://127.0.0.1:8333", "b", "http://127.0.0.1:8333"},
		{"", "b", ""},
	} {
		if got := NormalizeEndpoint(c[0], c[1]); got != c[2] {
			t.Errorf("NormalizeEndpoint(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
