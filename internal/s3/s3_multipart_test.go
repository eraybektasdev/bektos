package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// mpServer is a small S3 stand-in that understands multipart uploads.
type mpServer struct {
	mu       sync.Mutex
	parts    map[int]string // part number -> data
	failPart int            // this part answers 500 ...
	failFor  int            // ... this many times (-1 = always)
	tries    map[int]int
	whole    string // body of a plain PUT
	plainPut bool
	started  bool
	aborted  bool
	complete string // body of the Complete request
	badDone  bool   // Complete answers 200 with an <Error> body
}

func (m *mpServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		q := r.URL.Query()
		b, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == "POST" && q.Has("uploads"):
			m.started = true
			m.parts = map[int]string{}
			m.tries = map[int]int{}
			_, _ = w.Write([]byte(`<InitiateMultipartUploadResult><UploadId>UP1</UploadId></InitiateMultipartUploadResult>`))
		case r.Method == "PUT" && q.Get("uploadId") == "UP1":
			var n int
			fmt.Sscan(q.Get("partNumber"), &n)
			m.tries[n]++
			if n == m.failPart && (m.failFor < 0 || m.tries[n] <= m.failFor) {
				w.WriteHeader(500)
				_, _ = w.Write([]byte(`<Error><Code>InternalError</Code><Message>x</Message></Error>`))
				return
			}
			m.parts[n] = string(b)
			w.Header().Set("ETag", fmt.Sprintf(`"etag%d"`, n))
		case r.Method == "POST" && q.Get("uploadId") == "UP1":
			m.complete = string(b)
			if m.badDone {
				_, _ = w.Write([]byte(`<Error><Code>InternalError</Code><Message>birlestirilemedi</Message></Error>`))
				return
			}
			_, _ = w.Write([]byte(`<CompleteMultipartUploadResult><Key>k</Key></CompleteMultipartUploadResult>`))
		case r.Method == "DELETE" && q.Get("uploadId") == "UP1":
			m.aborted = true
			w.WriteHeader(204)
		case r.Method == "PUT":
			m.plainPut = true
			m.whole = string(b)
		}
	})
}

func newMP(t *testing.T, ps int64) (*mpServer, *Client) {
	t.Helper()
	m := &mpServer{}
	srv := httptest.NewServer(m.handler())
	t.Cleanup(srv.Close)
	c := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"})
	c.PartSize = ps
	return m, c
}

func (m *mpServer) assembled() string {
	var sb strings.Builder
	for i := 1; i <= len(m.parts); i++ {
		sb.WriteString(m.parts[i])
	}
	return sb.String()
}

const mpData = "0123456789abcdefghijklmnopqrstuvwxy" // 35 bytes

func TestPutMultipartAboveLimit(t *testing.T) {
	m, c := newMP(t, 10)
	if err := c.Put(context.Background(), "k", bytes.NewReader([]byte(mpData)), int64(len(mpData))); err != nil {
		t.Fatal(err)
	}
	if !m.started || m.plainPut || m.aborted {
		t.Fatalf("started=%v plainPut=%v aborted=%v", m.started, m.plainPut, m.aborted)
	}
	if len(m.parts) != 4 || m.assembled() != mpData || len(m.parts[4]) != 5 {
		t.Fatalf("parts: %#v", m.parts)
	}
	want := regexp.MustCompile(`^<CompleteMultipartUpload>(<Part><PartNumber>\d</PartNumber><ETag>"etag\d"</ETag></Part>){4}</CompleteMultipartUpload>$`)
	if !want.MatchString(m.complete) || strings.Index(m.complete, "<PartNumber>1<") > strings.Index(m.complete, "<PartNumber>4<") {
		t.Fatalf("complete body: %s", m.complete)
	}
}

func TestPutSmallIsSinglePut(t *testing.T) {
	m, c := newMP(t, 100)
	if err := c.Put(context.Background(), "k", strings.NewReader(mpData), int64(len(mpData))); err != nil {
		t.Fatal(err)
	}
	if m.started || !m.plainPut || m.whole != mpData {
		t.Fatalf("a small object must be one PUT: started=%v plain=%v", m.started, m.plainPut)
	}
}

// a reader that is not an io.ReaderAt is streamed part by part
func TestPutMultipartStreamingReader(t *testing.T) {
	m, c := newMP(t, 10)
	if err := c.Put(context.Background(), "k", struct{ io.Reader }{strings.NewReader(mpData)}, int64(len(mpData))); err != nil {
		t.Fatal(err)
	}
	if m.assembled() != mpData || len(m.parts) != 4 {
		t.Fatalf("parts: %#v", m.parts)
	}
}

func TestPutMultipartRetriesAFailedPart(t *testing.T) {
	m, c := newMP(t, 10)
	m.failPart, m.failFor = 2, 1
	if err := c.Put(context.Background(), "k", bytes.NewReader([]byte(mpData)), int64(len(mpData))); err != nil {
		t.Fatalf("a part that fails once must be retried: %v", err)
	}
	if m.tries[2] != 2 || m.assembled() != mpData || m.aborted {
		t.Fatalf("tries=%v aborted=%v", m.tries, m.aborted)
	}
}

func TestPutMultipartAbortsOnFailure(t *testing.T) {
	m, c := newMP(t, 10)
	m.failPart, m.failFor = 2, -1
	err := c.Put(context.Background(), "k", bytes.NewReader([]byte(mpData)), int64(len(mpData)))
	if err == nil || !strings.Contains(err.Error(), "parça 2") || !m.aborted || m.complete != "" {
		t.Fatalf("err=%v aborted=%v complete=%q", err, m.aborted, m.complete)
	}
	if m.tries[2] != partTries {
		t.Fatalf("part tried %d times", m.tries[2])
	}
	// a streaming reader cannot be rewound, so it is not retried
	m2, c2 := newMP(t, 10)
	m2.failPart, m2.failFor = 2, 1
	if err := c2.Put(context.Background(), "k", struct{ io.Reader }{strings.NewReader(mpData)}, int64(len(mpData))); err == nil || !m2.aborted || m2.tries[2] != 1 {
		t.Fatalf("err=%v aborted=%v tries=%v", err, m2.aborted, m2.tries)
	}
}

func TestPutMultipartCompleteErrorInBody(t *testing.T) {
	m, c := newMP(t, 10)
	m.badDone = true
	err := c.Put(context.Background(), "k", bytes.NewReader([]byte(mpData)), int64(len(mpData)))
	if err == nil || !strings.Contains(err.Error(), "birlestirilemedi") || !m.aborted {
		t.Fatalf("a 200 answer carrying an <Error> is a failure: err=%v aborted=%v", err, m.aborted)
	}
}

// A depot that accepts the connection and then neither answers nor sends data must not block forever.
func TestClientStallIsCut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bkt/head" {
			<-release // never answers
			return
		}
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("abc"))
		w.(http.Flusher).Flush()
		<-release // stops sending in the middle of the body
	}))
	defer srv.Close()
	defer close(release)
	c := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"})
	c.HTTP = newHTTPClient(300 * time.Millisecond)
	start := time.Now()
	if _, _, err := c.Get(context.Background(), "head"); err == nil {
		t.Fatal("a stalled answer must fail")
	}
	rc, _, err := c.Get(context.Background(), "body")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(rc); err == nil {
		t.Fatal("a body that stops flowing must fail, not hang")
	}
	rc.Close()
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

// slowReader hands out its bytes in small pieces with a pause between them: a slow uplink that keeps moving.
type slowReader struct {
	left  int
	pause time.Duration
}

func (s *slowReader) Read(p []byte) (int, error) {
	if s.left == 0 {
		return 0, io.EOF
	}
	time.Sleep(s.pause)
	n := min(len(p), 1024, s.left)
	for i := 0; i < n; i++ {
		p[i] = 'x'
	}
	s.left -= n
	return n, nil
}

// A slow but steadily moving upload must not be cut: the stall window is "no byte in either direction", not "no
// answer yet". The read side of the connection waits for the reply the whole time the body is being written; before
// the fix its deadline (set when the wait began) expired mid-upload and the transfer died after one stall period.
func TestSlowSteadyUploadIsNotCut(t *testing.T) {
	var got int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		got = n
	}))
	defer srv.Close()
	c := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"})
	stall := 400 * time.Millisecond
	c.HTTP = newHTTPClient(stall)
	// 24 pieces, 50 ms apart: 1.2 s in all, three times the stall window, but never silent for more than 50 ms
	total := 24 * 1024
	if err := c.Put(context.Background(), "k", &slowReader{left: total, pause: 50 * time.Millisecond}, int64(total)); err != nil {
		t.Fatalf("a slow upload that keeps moving must succeed: %v", err)
	}
	if got != int64(total) {
		t.Fatalf("server received %d of %d bytes", got, total)
	}
}

// ... while a connection that goes silent in both directions is still cut after the stall window, and one that keeps
// writing keeps a pending read alive.
func TestStallConnActivityInEitherDirection(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() { _, _ = io.Copy(io.Discard, b) }() // the far end takes whatever is written
	sc := &stallConn{Conn: a, stall: 250 * time.Millisecond}
	readErr := make(chan error, 1)
	go func() { _, err := sc.Read(make([]byte, 1)); readErr <- err }() // waits for a reply, as the transport's read loop does
	start := time.Now()
	for time.Since(start) < 900*time.Millisecond { // writes keep flowing for 3.6 stall windows
		if _, err := sc.Write([]byte("x")); err != nil {
			t.Fatalf("write: %v", err)
		}
		time.Sleep(40 * time.Millisecond)
	}
	select {
	case err := <-readErr:
		t.Fatalf("the pending read was cut while the connection was busy writing: %v", err)
	default:
	}
	select { // silence now: the read must give up within about one stall window
	case err := <-readErr:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("want a timeout, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a silent connection was not cut")
	}
}
