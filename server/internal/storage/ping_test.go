package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeS3 answers HEAD requests: bucket-level HEAD with bucketStatus, object HEAD with objectStatus.
func fakeS3(t *testing.T, bucketStatus, objectStatus int) *S3 {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Trim(r.URL.Path, "/") == "b" {
			w.WriteHeader(bucketStatus)
			return
		}
		w.WriteHeader(objectStatus)
	}))
	t.Cleanup(srv.Close)
	st, err := NewS3(S3Config{Endpoint: srv.URL, Region: "r", Bucket: "b", AccessKeyID: "AKID", SecretKey: "secret", ForcePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Keys limited to object actions get 403 on HeadBucket but can still use the bucket.
func TestPingWithObjectOnlyKey(t *testing.T) {
	ctx := context.Background()
	if err := fakeS3(t, 200, 404).Ping(ctx); err != nil {
		t.Fatalf("bucket ok: %v", err)
	}
	if err := fakeS3(t, 403, 404).Ping(ctx); err != nil {
		t.Fatalf("object-only key should pass: %v", err)
	}
	if err := fakeS3(t, 403, 403).Ping(ctx); err == nil {
		t.Fatal("wrong credentials passed")
	}
	if err := fakeS3(t, 404, 404).Ping(ctx); err == nil {
		t.Fatal("missing bucket passed")
	}
}
