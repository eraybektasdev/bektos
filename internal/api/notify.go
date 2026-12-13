package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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

// notify: olay türü belirtilmeyen düz uyarı (eski çağrılar ve testler); her kanala gider.
func (s *Server) notify(msg string) {
	s.emit(Event{Kind: "custom", Level: "warn", Title: msg})
}

func (s *Server) webhookStatus() map[string]any {
	raw, _ := s.st.GetSetting(notifyKey)
	host := ""
	if u, err := url.Parse(raw); err == nil {
		host = u.Host // the path usually holds the secret token, so only the host is ever shown
	}
	return map[string]any{"configured": raw != "", "host": host}
}

// emailStatus: parola ve kayıtlı gizli bilgi dışında e-posta ayarı.
func (s *Server) emailStatus() map[string]any {
	c, ok := s.loadEmail()
	if !ok {
		return map[string]any{"configured": false}
	}
	return map[string]any{"configured": true, "local": c.Local, "host": c.Host, "port": c.Port, "security": c.Security,
		"username": c.Username, "has_password": c.Password != "", "from": c.From, "to": c.To}
}

// notifyStatus: GET /notify. Eski alanlar (configured, host) webhook'u anlatır; ayrıntılar webhook/email/prefs altındadır.
func (s *Server) notifyStatus(w http.ResponseWriter, r *http.Request) {
	wh := s.webhookStatus()
	prefs := s.loadPrefs()
	writeJSON(w, 200, map[string]any{
		"configured": wh["configured"], "host": wh["host"],
		"webhook": wh, "email": s.emailStatus(),
		"events": notifyEventKeys, "prefs": prefs, "quiet_now": prefs.Quiet.inQuiet(time.Now()),
	})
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
	s.audit(r, "notify.set", "")
	s.notifyStatus(w, r)
}

func (s *Server) notifyClear(w http.ResponseWriter, r *http.Request) {
	_ = s.st.DeleteSetting(notifyKey)
	s.audit(r, "notify.clear", "")
	s.notifyStatus(w, r)
}

// notifyTest: POST /notify/test {"channel":"webhook"|"email"} (boş gövde = webhook).
func (s *Server) notifyTest(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Channel string `json:"channel"`
	}
	if err := decode(r, &b); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	switch b.Channel {
	case "", "webhook":
		raw, _ := s.st.GetSetting(notifyKey)
		if raw == "" {
			writeErr(w, 400, "bildirim adresi ayarlı değil")
			return
		}
		if err := s.postWebhook(ctx, raw, "bektOS: test bildirimi"); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	case "email":
		c, ok := s.loadEmail()
		if !ok {
			writeErr(w, 400, "e-posta ayarlı değil")
			return
		}
		if err := s.sendMail(ctx, c, "[bektOS] test bildirimi", "Bu bir bektOS test iletisidir. Bu iletiyi alıyorsanız e-posta bildirimleri çalışıyor.\n"); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	default:
		writeErr(w, 400, "kanal webhook ya da email olmalı")
		return
	}
	s.audit(r, "notify.test", b.Channel)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// notifyEmailSet: PUT /notify/email. Kaydetmeden önce test iletisi gönderilir; ulaşmazsa kaydedilmez.
// password boş + aynı sunucu/kullanıcı ise mevcut parola korunur.
func (s *Server) notifyEmailSet(w http.ResponseWriter, r *http.Request) {
	var b emailCfg
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if old, ok := s.loadEmail(); ok && !b.Local && !old.Local && b.Password == "" && b.Username != "" && b.Username == old.Username && strings.EqualFold(b.Host, old.Host) {
		b.Password = old.Password
	}
	c, err := validateEmail(b, s.notifyAllowLocal)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	where := c.Host
	if c.Local {
		where = "yerel"
	}
	if err := s.sendMail(ctx, c, "[bektOS] e-posta bildirimleri bağlandı", "bektOS e-posta bildirimleri bu adrese gönderilecek. Bu iletiyi alıyorsanız ayar doğrudur.\n"); err != nil {
		s.audit(r, "notify.email.failed", where)
		writeErr(w, 400, "test iletisi gönderilemedi, kaydedilmedi: "+err.Error())
		return
	}
	raw, _ := json.Marshal(c)
	if err := s.st.SetSetting(notifyEmailKey, string(raw)); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.audit(r, "notify.email.set", where+" -> "+strings.Join(c.To, ","))
	s.notifyStatus(w, r)
}

func (s *Server) notifyEmailClear(w http.ResponseWriter, r *http.Request) {
	_ = s.st.DeleteSetting(notifyEmailKey)
	s.audit(r, "notify.email.clear", "")
	s.notifyStatus(w, r)
}

// notifyPrefsSet: PUT /notify/prefs {"events":{anahtar:{panel,webhook,email}},"quiet":{...}}. Gönderilmeyen alan değişmez.
func (s *Server) notifyPrefsSet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Events map[string]chanSel `json:"events"`
		Quiet  *quietCfg          `json:"quiet"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	p := s.loadPrefs()
	for k, v := range b.Events {
		if !validEventKey(k) {
			writeErr(w, 400, "bilinmeyen olay: "+clip(k, 40))
			return
		}
		p.Events[k] = v
	}
	if b.Quiet != nil {
		q := *b.Quiet
		if q.TZ == "" {
			q.TZ = quietDefaultTZ
		}
		if err := validateQuiet(q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		p.Quiet = q
	}
	raw, _ := json.Marshal(p)
	if err := s.st.SetSetting(notifyPrefsKey, string(raw)); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	detail := "sessiz saat kapalı"
	if p.Quiet.Enabled {
		detail = fmt.Sprintf("sessiz saat %s-%s %s", p.Quiet.Start, p.Quiet.End, p.Quiet.TZ)
	}
	off := []string{}
	for _, k := range notifyEventKeys {
		if v := p.Events[k]; !v.Panel && !v.Webhook && !v.Email {
			off = append(off, k)
		}
	}
	if len(off) > 0 {
		detail += "; tamamen kapalı: " + strings.Join(off, ",")
	}
	s.audit(r, "notify.prefs", detail)
	s.notifyStatus(w, r)
}

// notificationsList: GET /notifications?limit=&offset=&unread=1 → {items,total,unread}. Okundu bilgisi oturumdaki kullanıcıya aittir
// (token'da kullanıcı yoktur: hepsi okunmamış görünür).
func (s *Server) notificationsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 30, 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeErr(w, 400, "limit 1-200 olmalı")
			return
		}
		limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 100000 {
			writeErr(w, 400, "offset geçersiz")
			return
		}
		offset = n
	}
	uid := userOf(r).ID
	items, total, err := s.st.ListNotifications(uid, limit, offset, q.Get("unread") == "1")
	if err != nil {
		writeErr(w, 500, "bildirimler okunamadı")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "unread": s.st.UnreadNotifications(uid)})
}

// notificationsRead: POST /notifications/read {"ids":[…]} ya da {"all":true}: yalnızca çağıranın okundu durumunu değiştirir.
func (s *Server) notificationsRead(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []int64 `json:"ids"`
		All bool    `json:"all"`
	}
	if err := decode(r, &b); err != nil || (!b.All && len(b.IDs) == 0) || len(b.IDs) > 200 {
		writeErr(w, 400, "ids (en çok 200) ya da all:true gerekli")
		return
	}
	uid := userOf(r).ID
	if uid <= 0 {
		writeErr(w, 403, "okundu durumu için kullanıcı oturumu gerekli")
		return
	}
	ids := b.IDs
	if b.All {
		ids = nil
	}
	if err := s.st.MarkNotificationsRead(uid, ids); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	writeJSON(w, 200, map[string]any{"unread": s.st.UnreadNotifications(uid)})
}

// notificationsClear: DELETE /notifications?confirm=1: bildirim geçmişini herkes için siler (geri alınamaz).
func (s *Server) notificationsClear(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("confirm") != "1" {
		writeErr(w, 400, "geçmişi silmek için confirm=1 gerekli (geri alınamaz)")
		return
	}
	n, err := s.st.ClearNotifications()
	if err != nil {
		writeErr(w, 500, "silinemedi")
		return
	}
	s.audit(r, "notifications.clear", strconv.FormatInt(n, 10)+" kayıt")
	writeJSON(w, 200, map[string]any{"deleted": n})
}
