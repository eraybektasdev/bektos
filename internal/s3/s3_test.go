package s3

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// AWS Signature V4 test-suite vector "get-vanilla" (documented by AWS).
func TestSignAWSVector(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://example.amazonaws.com/", nil)
	now := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	sign(r, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "service", now, false)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, " +
		"Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := r.Header.Get("Authorization"); got != want {
		t.Fatalf("signature mismatch\n got %s\nwant %s", got, want)
	}
}

func TestValidateEndpoint(t *testing.T) {
	for _, ok := range []string{"", "https://s3.example.com", "https://abc.r2.cloudflarestorage.com", "http://127.0.0.1:9000", "http://localhost:9000"} {
		if err := ValidateEndpoint(ok); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://s3.example.com", "ftp://x.com", "https://user:pw@x.com", "https://x.com/path", "https://x.com?a=b", "https://169.254.169.254", "file:///etc", "s3.example.com"} {
		if err := ValidateEndpoint(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestClientAgainstFakeServer(t *testing.T) {
	objs := map[string]string{}
	var lastAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		if !strings.HasPrefix(lastAuth, "AWS4-HMAC-SHA256 Credential=AK/") || r.Header.Get("x-amz-content-sha256") != "UNSIGNED-PAYLOAD" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>imza yok</Message></Error>`))
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/bkt/")
		switch {
		case r.Method == "PUT":
			b, _ := io.ReadAll(r.Body)
			objs[key] = string(b)
		case r.Method == "GET" && r.URL.Query().Get("list-type") == "2":
			p := r.URL.Query().Get("prefix")
			tok := r.URL.Query().Get("continuation-token")
			w.Write([]byte(`<ListBucketResult>`))
			if tok == "" {
				w.Write([]byte(`<IsTruncated>true</IsTruncated><NextContinuationToken>T2</NextContinuationToken>`))
				w.Write([]byte(`<Contents><Key>` + p + `a.tar.gz</Key><Size>3</Size><LastModified>2026-01-01T10:00:00.000Z</LastModified></Contents>`))
			} else {
				w.Write([]byte(`<IsTruncated>false</IsTruncated><Contents><Key>` + p + `b.tar.gz</Key><Size>5</Size><LastModified>2026-01-02T10:00:00.000Z</LastModified></Contents>`))
			}
			w.Write([]byte(`</ListBucketResult>`))
		case r.Method == "GET":
			v, ok := objs[key]
			if !ok {
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>yok</Message></Error>`))
				return
			}
			_, _ = w.Write([]byte(v))
		case r.Method == "DELETE":
			delete(objs, key)
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	c := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"})
	ctx := context.Background()
	if err := c.Put(ctx, "p/x y+z.txt", strings.NewReader("merhaba"), 7); err != nil || objs["p/x y+z.txt"] != "merhaba" {
		t.Fatalf("put: %v %v", err, objs)
	}
	rc, _, err := c.Get(ctx, "p/x y+z.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "merhaba" {
		t.Fatalf("get: %q", b)
	}
	if _, _, err := c.Get(ctx, "yok"); err == nil || !strings.Contains(err.Error(), "NoSuchKey") {
		t.Fatalf("error should carry the S3 code: %v", err)
	}
	l, err := c.List(ctx, "d/")
	if err != nil || len(l) != 2 || l[0].Key != "d/a.tar.gz" || l[1].Size != 5 {
		t.Fatalf("list (pagination): %v %v", l, err)
	}
	if err := c.Delete(ctx, "p/x y+z.txt"); err != nil || len(objs) != 0 {
		t.Fatalf("delete: %v", err)
	}
	bad := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"})
	bad.Now = func() time.Time { return time.Now() }
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`<Error><Code>SignatureDoesNotMatch</Code><Message>x</Message></Error>`))
	})
	if err := bad.Put(ctx, "k", strings.NewReader("x"), 1); err == nil || !strings.Contains(err.Error(), "SignatureDoesNotMatch") {
		t.Fatalf("server errors must surface: %v", err)
	}
}
