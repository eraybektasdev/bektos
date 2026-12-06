// Package cloudflare is a minimal Cloudflare DNS client (zones and records only).
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const DefaultBase = "https://api.cloudflare.com/client/v4"

var idRe = regexp.MustCompile(`^[a-f0-9]{32}$`)

func ValidID(s string) bool { return idRe.MatchString(s) }

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

func New(token string) *Client {
	return &Client{Base: DefaultBase, Token: token, HTTP: &http.Client{Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Record struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  bool   `json:"proxied"`
	Priority *int   `json:"priority,omitempty"`
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare'e ulaşılamadı")
	}
	defer resp.Body.Close()
	var env struct {
		Success bool                       `json:"success"`
		Errors  []struct{ Message string } `json:"errors"`
		Result  json.RawMessage            `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&env); err != nil {
		return fmt.Errorf("Cloudflare yanıtı okunamadı (%d)", resp.StatusCode)
	}
	if !env.Success {
		msg := fmt.Sprintf("Cloudflare hatası (%d)", resp.StatusCode)
		if len(env.Errors) > 0 {
			msg += ": " + env.Errors[0].Message
		}
		return fmt.Errorf("%s", msg)
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (c *Client) Verify(ctx context.Context) error {
	return c.do(ctx, "GET", "/user/tokens/verify", nil, nil)
}

func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	var z []Zone
	err := c.do(ctx, "GET", "/zones?per_page=50", nil, &z)
	return z, err
}

func (c *Client) Records(ctx context.Context, zone string) ([]Record, error) {
	if !ValidID(zone) {
		return nil, fmt.Errorf("geçersiz bölge")
	}
	var r []Record
	err := c.do(ctx, "GET", "/zones/"+zone+"/dns_records?per_page=200", nil, &r)
	return r, err
}

func (c *Client) Create(ctx context.Context, zone string, r Record) (Record, error) {
	if !ValidID(zone) {
		return r, fmt.Errorf("geçersiz bölge")
	}
	var out Record
	err := c.do(ctx, "POST", "/zones/"+zone+"/dns_records", r, &out)
	return out, err
}

func (c *Client) Update(ctx context.Context, zone, id string, r Record) (Record, error) {
	if !ValidID(zone) || !ValidID(id) {
		return r, fmt.Errorf("geçersiz kimlik")
	}
	var out Record
	err := c.do(ctx, "PUT", "/zones/"+zone+"/dns_records/"+id, r, &out)
	return out, err
}

func (c *Client) Delete(ctx context.Context, zone, id string) error {
	if !ValidID(zone) || !ValidID(id) {
		return fmt.Errorf("geçersiz kimlik")
	}
	return c.do(ctx, "DELETE", "/zones/"+zone+"/dns_records/"+id, nil, nil)
}

var types = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "TXT": true, "MX": true, "CAA": true}

// Check validates a record before it is sent; Cloudflare checks again, this keeps junk out.
func (r Record) Check() error {
	if !types[r.Type] {
		return fmt.Errorf("kayıt türü desteklenmiyor (A, AAAA, CNAME, TXT, MX, CAA)")
	}
	if r.Name == "" || len(r.Name) > 255 || r.Content == "" || len(r.Content) > 2000 {
		return fmt.Errorf("ad ve değer gerekli (en çok 255 / 2000 karakter)")
	}
	for _, s := range []string{r.Name, r.Content} {
		if strings.ContainsAny(s, "\r\n\x00") {
			return fmt.Errorf("satır sonu karakteri olamaz")
		}
	}
	if r.TTL != 1 && (r.TTL < 60 || r.TTL > 86400) {
		return fmt.Errorf("TTL 1 (otomatik) ya da 60-86400 olmalı")
	}
	switch r.Type {
	case "A":
		if ip := net.ParseIP(r.Content); ip == nil || ip.To4() == nil {
			return fmt.Errorf("A kaydı için geçerli bir IPv4 adresi gerekli")
		}
	case "AAAA":
		if ip := net.ParseIP(r.Content); ip == nil || ip.To4() != nil {
			return fmt.Errorf("AAAA kaydı için geçerli bir IPv6 adresi gerekli")
		}
	}
	if r.Type == "MX" && (r.Priority == nil || *r.Priority < 0 || *r.Priority > 65535) {
		return fmt.Errorf("MX için 0-65535 arası öncelik gerekli")
	}
	if r.Proxied && r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME" {
		return fmt.Errorf("bu tür Cloudflare proxy'sine alınamaz")
	}
	return nil
}
