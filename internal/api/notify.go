package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

const notifyKey = "notify_webhook"

// notifyClient refuses to connect to loopback/private/link-local addresses (checked on the
// resolved IP at dial time, so DNS tricks cannot reach the host's internal services) and does
// not follow redirects. allowLocal is for tests only.
func notifyClient(allowLocal bool) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		h, _, _ := net.SplitHostPort(address)
		ip := net.ParseIP(h)
		if !allowLocal && (ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()) {
			return fmt.Errorf("iç ağ adreslerine bildirim gönderilmez")
		}
		return nil
	}}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func validWebhook(raw string, allowHTTP bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || len(raw) > 500 {
		return nil, fmt.Errorf("geçersiz adres")
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return nil, fmt.Errorf("adres https:// ile başlamalı")
	}
	if u.User != nil {
		return nil, fmt.Errorf("adreste kullanıcı bilgisi olmamalı")
	}
	return u, nil
}

// postWebhook sends the message in a shape Slack, Discord, Mattermost and generic receivers accept.
func (s *Server) postWebhook(ctx context.Context, raw, msg string) error {
	body, _ := json.Marshal(map[string]string{"text": msg, "content": msg})
	req, err := http.NewRequestWithContext(ctx, "POST", raw, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.notifyHTTP().Do(req)
	if err != nil {
		return fmt.Errorf("gönderilemedi: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("alıcı %d döndürdü", resp.StatusCode)
	}
	return nil
}

func (s *Server) notifyHTTP() *http.Client { return notifyClient(s.notifyAllowLocal) }

// notify sends msg to the configured webhook in the background; failures go to the audit log.
func (s *Server) notify(msg string) {
	raw, _ := s.st.GetSetting(notifyKey)
	if raw == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.postWebhook(ctx, raw, "bektOS: "+msg); err != nil {
			s.st.Audit("bildirim", "notify.failed", err.Error())
		}
	}()
}

func (s *Server) notifyStatus(w http.ResponseWriter, r *http.Request) {
	raw, _ := s.st.GetSetting(notifyKey)
	host := ""
	if u, err := url.Parse(raw); err == nil {
		host = u.Host // the path usually holds the secret token, so only the host is ever shown
	}
	writeJSON(w, 200, map[string]any{"configured": raw != "", "host": host})
}

func (s *Server) notifySet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		URL string `json:"url"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, err := validWebhook(b.URL, s.notifyAllowLocal); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.postWebhook(ctx, b.URL, "bektOS: bildirimler bağlandı ✔"); err != nil {
		writeErr(w, 400, "test mesajı gönderilemedi, kaydedilmedi: "+err.Error())
		return
	}
	if err := s.st.SetSetting(notifyKey, b.URL); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.st.Audit(userOf(r).Username, "notify.set", "")
	s.notifyStatus(w, r)
}

func (s *Server) notifyClear(w http.ResponseWriter, r *http.Request) {
	_ = s.st.DeleteSetting(notifyKey)
	s.st.Audit(userOf(r).Username, "notify.clear", "")
	s.notifyStatus(w, r)
}

func (s *Server) notifyTest(w http.ResponseWriter, r *http.Request) {
	raw, _ := s.st.GetSetting(notifyKey)
	if raw == "" {
		writeErr(w, 400, "bildirim adresi ayarlı değil")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.postWebhook(ctx, raw, "bektOS: test bildirimi"); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
