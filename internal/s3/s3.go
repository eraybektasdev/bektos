// Package s3 is a minimal S3-compatible object-storage client (AWS S3, Cloudflare R2, Backblaze B2,
// Wasabi, MinIO, DigitalOcean/Hetzner Spaces…): Signature V4, upload, download, list, delete.
// Uploads use UNSIGNED-PAYLOAD over TLS so large archives stream from disk without being hashed twice.
package s3

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type Config struct {
	Endpoint  string // empty = AWS (virtual-hosted style); otherwise https://host (path style)
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
}

type Object struct {
	Key          string
	Size         int64
	LastModified time.Time
}

type Client struct {
	Cfg  Config
	HTTP *http.Client
	Now  func() time.Time
	// PartSize is the size of one multipart-upload part, and the size above which Put goes multipart (0 = 64 MiB).
	PartSize int64
}

const (
	defaultPartSize = 64 << 20
	maxParts        = 10000 // S3's limit per upload
	connectTimeout  = 30 * time.Second
	// stallTimeout: a connection that moves no byte for this long is cut (a depot that holds the connection open without
	// sending or taking data would otherwise block an upload or a restore until the caller's deadline, or forever).
	stallTimeout = 5 * time.Minute
	partTries    = 3
)

func New(c Config) *Client {
	return &Client{Cfg: c, HTTP: newHTTPClient(stallTimeout), Now: time.Now}
}

// newHTTPClient builds a client with connect/handshake limits and a per-read/write stall limit. There is deliberately no
// overall Client.Timeout: a multi-GB transfer is bounded by the caller's context, not by a fixed duration.
func newHTTPClient(stall time.Duration) *http.Client {
	d := &net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}
	return &http.Client{Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := d.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &stallConn{Conn: c, stall: stall}, nil
		},
		TLSHandshakeTimeout: connectTimeout,
		IdleConnTimeout:     60 * time.Second,
		MaxIdleConns:        4,
	}}
}

// stallConn cuts a connection that moves no byte in either direction for the stall period. The window is activity
// based: a byte moved in one direction renews the deadline of the other too. Per-call deadlines alone were wrong for
// uploads: the transport's read loop waits for the reply the whole time the body is being written, its read deadline
// (set when the wait began) ran out after one stall period and a slow but steady upload of a big archive died in the
// middle although every write was making progress.
type stallConn struct {
	net.Conn
	stall time.Duration
}

// writeChunk bounds how much one underlying Write is asked to move, so a huge buffer on a slow link renews the
// deadline as it progresses instead of having to finish inside one window.
const writeChunk = 64 << 10

func (c *stallConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.stall))
	return c.Conn.Read(p)
}

func (c *stallConn) Write(p []byte) (int, error) {
	total := 0
	for {
		d := time.Now().Add(c.stall)
		_ = c.Conn.SetWriteDeadline(d)
		_ = c.Conn.SetReadDeadline(d) // a pending Read (waiting for the reply) stays alive as long as we are sending
		chunk := p
		if len(chunk) > writeChunk {
			chunk = chunk[:writeChunk]
		}
		n, err := c.Conn.Write(chunk)
		total += n
		if err != nil {
			return total, err
		}
		p = p[len(chunk):]
		if len(p) == 0 {
			return total, nil
		}
	}
}

// ValidateEndpoint allows https (and plain http only for loopback, e.g. a local MinIO) and refuses
// the cloud metadata address range.
func ValidateEndpoint(e string) error {
	if e == "" {
		return nil
	}
	u, err := url.Parse(e)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("geçersiz adres (örn. https://s3.example.com)")
	}
	host := u.Hostname()
	loop := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loop) {
		return fmt.Errorf("adres https:// ile başlamalı")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return fmt.Errorf("bu adres kullanılamaz")
	}
	return nil
}

func (c *Client) target(key string) (*url.URL, error) {
	var u url.URL
	switch {
	case c.Cfg.Endpoint != "":
		b, err := url.Parse(c.Cfg.Endpoint)
		if err != nil {
			return nil, err
		}
		u = url.URL{Scheme: b.Scheme, Host: b.Host, Path: "/" + c.Cfg.Bucket + "/" + key}
	default:
		u = url.URL{Scheme: "https", Host: c.Cfg.Bucket + ".s3." + c.Cfg.Region + ".amazonaws.com", Path: "/" + key}
	}
	return &u, nil
}

func uriEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// sign adds a Signature V4 Authorization header. signContentHash adds x-amz-content-sha256 to the
// signed headers (S3 requires it; the generic AWS test vectors do not use it).
func sign(r *http.Request, payloadHash, access, secret, region, service string, now time.Time, signContentHash bool) {
	amz := now.UTC().Format("20060102T150405Z")
	day := amz[:8]
	r.Header.Set("x-amz-date", amz)
	if signContentHash {
		r.Header.Set("x-amz-content-sha256", payloadHash)
	}
	names := []string{"host", "x-amz-date"}
	if signContentHash {
		names = append(names, "x-amz-content-sha256")
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, n := range names {
		v := r.Header.Get(n)
		if n == "host" {
			v = r.URL.Host
		}
		ch.WriteString(n + ":" + strings.TrimSpace(v) + "\n")
	}
	q := r.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qs []string
	for _, k := range keys {
		vs := q[k]
		sort.Strings(vs)
		for _, v := range vs {
			qs = append(qs, uriEncode(k, false)+"="+uriEncode(v, false))
		}
	}
	signed := strings.Join(names, ";")
	canon := strings.Join([]string{r.Method, uriEncode(r.URL.Path, true), strings.Join(qs, "&"), ch.String(), signed, payloadHash}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	sum := sha256.Sum256([]byte(canon))
	sts := "AWS4-HMAC-SHA256\n" + amz + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	k := hmacSHA([]byte("AWS4"+secret), day)
	k = hmacSHA(k, region)
	k = hmacSHA(k, service)
	k = hmacSHA(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA(k, sts))
	r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+access+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

func (c *Client) do(ctx context.Context, method, key string, query url.Values, body io.Reader, size int64) (*http.Response, error) {
	u, err := c.target(key)
	if err != nil {
		return nil, err
	}
	if query != nil {
		u.RawQuery = query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	sign(req, "UNSIGNED-PAYLOAD", c.Cfg.AccessKey, c.Cfg.SecretKey, c.Cfg.Region, "s3", c.Now(), true)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		var e struct{ Code, Message string }
		_ = xml.Unmarshal(b, &e)
		if e.Code != "" {
			return nil, fmt.Errorf("S3 %d %s: %s", resp.StatusCode, e.Code, e.Message)
		}
		return nil, fmt.Errorf("S3 HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// Put uploads size bytes from r under key. Up to PartSize it is one PUT; a single PUT is limited to 5 GB (AWS S3, R2),
// so anything larger goes as a multipart upload. A reader that is also an io.ReaderAt (a file) lets a failed part be retried.
func (c *Client) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	ps := c.PartSize
	if ps <= 0 {
		ps = defaultPartSize
	}
	if size > ps {
		return c.putMultipart(ctx, key, r, size, ps)
	}
	resp, err := c.do(ctx, "PUT", key, nil, r, size)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *Client) putMultipart(ctx context.Context, key string, r io.Reader, size, ps int64) (err error) {
	if need := (size + maxParts - 1) / maxParts; ps < need { // keep within the part-count limit
		ps = need
	}
	resp, err := c.do(ctx, "POST", key, url.Values{"uploads": {""}}, nil, 0)
	if err != nil {
		return err
	}
	var init struct {
		UploadID string `xml:"UploadId"`
	}
	err = xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&init)
	resp.Body.Close()
	if err != nil || init.UploadID == "" {
		return fmt.Errorf("çok parçalı yükleme başlatılamadı")
	}
	defer func() {
		if err != nil { // do not leave billable orphan parts behind; ctx may be the reason for the failure
			actx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if resp, aerr := c.do(actx, "DELETE", key, url.Values{"uploadId": {init.UploadID}}, nil, 0); aerr == nil {
				resp.Body.Close()
			}
		}
	}()
	ra, seekable := r.(io.ReaderAt)
	var parts strings.Builder
	parts.WriteString("<CompleteMultipartUpload>")
	for n, off := 1, int64(0); off < size; n++ {
		l := min(ps, size-off)
		var etag string
		for try := 1; ; try++ {
			var body io.Reader = io.LimitReader(r, l)
			if seekable {
				body = io.NewSectionReader(ra, off, l)
			}
			etag, err = c.putPart(ctx, key, init.UploadID, n, body, l)
			if err == nil {
				break
			}
			if !seekable || try >= partTries || ctx.Err() != nil {
				return fmt.Errorf("parça %d yüklenemedi: %w", n, err)
			}
		}
		fmt.Fprintf(&parts, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", n, etag)
		off += l
	}
	parts.WriteString("</CompleteMultipartUpload>")
	body := parts.String()
	resp, err = c.do(ctx, "POST", key, url.Values{"uploadId": {init.UploadID}}, strings.NewReader(body), int64(len(body)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// S3 may answer 200 and still report a failure in the body
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var res struct {
		XMLName xml.Name
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(b, &res) == nil && res.XMLName.Local == "Error" {
		return fmt.Errorf("S3 %s: %s", res.Code, res.Message)
	}
	return nil
}

func (c *Client) putPart(ctx context.Context, key, uploadID string, n int, body io.Reader, size int64) (string, error) {
	resp, err := c.do(ctx, "PUT", key, url.Values{"partNumber": {fmt.Sprint(n)}, "uploadId": {uploadID}}, body, size)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	etag := resp.Header.Get("ETag")
	if etag == "" {
		return "", fmt.Errorf("S3 parça için ETag vermedi")
	}
	return etag, nil
}

// Get returns the object body; the caller closes it.
func (c *Client) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	resp, err := c.do(ctx, "GET", key, nil, nil, 0)
	if err != nil {
		return nil, 0, err
	}
	return resp.Body, resp.ContentLength, nil
}

func (c *Client) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, "DELETE", key, nil, nil, 0)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// List returns every object whose key starts with prefix.
func (c *Client) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	token := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := c.do(ctx, "GET", "", q, nil, 0)
		if err != nil {
			return nil, err
		}
		var res struct {
			Truncated bool   `xml:"IsTruncated"`
			Next      string `xml:"NextContinuationToken"`
			Contents  []struct {
				Key          string    `xml:"Key"`
				Size         int64     `xml:"Size"`
				LastModified time.Time `xml:"LastModified"`
			} `xml:"Contents"`
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&res)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("liste okunamadı: %w", err)
		}
		for _, o := range res.Contents {
			out = append(out, Object{Key: o.Key, Size: o.Size, LastModified: o.LastModified})
		}
		if !res.Truncated || res.Next == "" {
			break
		}
		token = res.Next
	}
	return out, nil
}
