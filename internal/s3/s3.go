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
}

func New(c Config) *Client {
	return &Client{Cfg: c, HTTP: &http.Client{}, Now: time.Now}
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

// Put uploads size bytes from r under key.
func (c *Client) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	resp, err := c.do(ctx, "PUT", key, nil, r, size)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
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
