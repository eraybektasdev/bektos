package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // sessiz saatler için saat dilimi veritabanı (sunucuda tzdata yoksa da çalışsın)

	"github.com/bektos/bektos/internal/store"
)

// Bildirim olayları: her olay için üç kanal seçilir (panel zili, webhook, e-posta); sessiz saatlerde dış kanallar susar.
// Ayarlar `notify_prefs` anahtarında JSON olarak durur; eksik olay varsayılan olarak her kanalda açıktır.
const (
	notifyPrefsKey = "notify_prefs"
	quietDefaultTZ = "UTC"
)

// notifyEventKeys: eşleme tablosundaki olaylar (sıra arayüzdeki sırayı belirler).
var notifyEventKeys = []string{"backup_failed", "site_down", "security_scan", "ssl_expiry", "disk_full", "memory_high", "login_failed", "wp_update", "sftp_quota", "site_link"}

func validEventKey(k string) bool {
	for _, x := range notifyEventKeys {
		if x == k {
			return true
		}
	}
	return false
}

type chanSel struct {
	Panel   bool `json:"panel"`
	Webhook bool `json:"webhook"`
	Email   bool `json:"email"`
}

type quietCfg struct {
	Enabled        bool   `json:"enabled"`
	Start          string `json:"start"` // HH:MM
	End            string `json:"end"`   // HH:MM (başlangıçtan küçükse gece yarısını aşar)
	TZ             string `json:"tz"`    // IANA adı, ör. Europe/Istanbul
	CriticalBypass bool   `json:"critical_bypass"`
}

type notifyPrefs struct {
	Events map[string]chanSel `json:"events"`
	Quiet  quietCfg           `json:"quiet"`
}

func defaultPrefs() notifyPrefs {
	p := notifyPrefs{Events: map[string]chanSel{}, Quiet: quietCfg{Start: "23:00", End: "07:00", TZ: quietDefaultTZ, CriticalBypass: true}}
	for _, k := range notifyEventKeys {
		p.Events[k] = chanSel{Panel: true, Webhook: true, Email: true}
	}
	return p
}

// loadPrefs saklı ayarı varsayılanlarla birleştirir; bozuk kayıt varsayılana düşer.
func (s *Server) loadPrefs() notifyPrefs {
	p := defaultPrefs()
	raw, err := s.st.GetSetting(notifyPrefsKey)
	if err != nil || raw == "" {
		return p
	}
	var in notifyPrefs
	if json.Unmarshal([]byte(raw), &in) != nil {
		return p
	}
	for k, v := range in.Events {
		if validEventKey(k) {
			p.Events[k] = v
		}
	}
	if _, err := parseHHMM(in.Quiet.Start); err == nil {
		if _, err := parseHHMM(in.Quiet.End); err == nil {
			p.Quiet = in.Quiet
			if p.Quiet.TZ == "" {
				p.Quiet.TZ = quietDefaultTZ
			}
		}
	}
	return p
}

func parseHHMM(v string) (int, error) {
	var h, m int
	if len(v) != 5 || v[2] != ':' {
		return 0, fmt.Errorf("saat SS:DD biçiminde olmalı")
	}
	if _, err := fmt.Sscanf(v, "%02d:%02d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("saat SS:DD biçiminde olmalı")
	}
	return h*60 + m, nil
}

func validateQuiet(q quietCfg) error {
	a, err := parseHHMM(q.Start)
	if err != nil {
		return fmt.Errorf("başlangıç: %v", err)
	}
	b, err := parseHHMM(q.End)
	if err != nil {
		return fmt.Errorf("bitiş: %v", err)
	}
	if a == b {
		return fmt.Errorf("başlangıç ve bitiş saati aynı olamaz")
	}
	if len(q.TZ) > 64 || strings.ContainsAny(q.TZ, " \\") || strings.Contains(q.TZ, "..") {
		return fmt.Errorf("saat dilimi geçersiz")
	}
	if _, err := time.LoadLocation(q.TZ); err != nil {
		return fmt.Errorf("saat dilimi tanınmıyor (ör. Europe/Istanbul)")
	}
	return nil
}

// inQuiet: now, sessiz saat aralığında mı.
func (q quietCfg) inQuiet(now time.Time) bool {
	if !q.Enabled {
		return false
	}
	a, e1 := parseHHMM(q.Start)
	b, e2 := parseHHMM(q.End)
	if e1 != nil || e2 != nil || a == b {
		return false
	}
	loc, err := time.LoadLocation(q.TZ)
	if err != nil {
		loc = time.UTC
	}
	t := now.In(loc)
	m := t.Hour()*60 + t.Minute()
	if a < b {
		return m >= a && m < b
	}
	return m >= a || m < b
}

// Event: bildirim olayı. Kind eşleme tablosundaki anahtardır (bilinmeyen anahtar her kanala gider).
type Event struct {
	Kind, Level, Title, Body, Site string
	Dedupe                         string        // doluysa aynı anahtarlı kayıt DedupeFor içinde varsa gönderilmez
	DedupeFor                      time.Duration // Dedupe için pencere
}

func levelOK(l string) string {
	switch l {
	case "info", "warn", "crit":
		return l
	}
	return "info"
}

// notifyParallel: aynı anda en fazla bu kadar webhook/e-posta gönderimi sürer (olay seli sunucuyu ve alıcıyı boğmasın).
const notifyParallel = 6

var notifySem = make(chan struct{}, notifyParallel)

// emit olayı panel kutusuna yazar, sessiz saat değilse webhook ve e-postaya arka planda gönderir.
// Gönderim sonucu (webhook, email, *_failed, quiet) kutudaki satıra yazılır; hatalar denetim kaydına düşer.
func (s *Server) emit(ev Event) {
	ev.Level = levelOK(ev.Level)
	ev.Title = clip(ev.Title, 200)
	ev.Body = clip(ev.Body, 1000)
	ev.Site = clip(ev.Site, 253)
	if ev.Title == "" {
		return
	}
	if ev.Dedupe != "" && s.dedupeHit(ev.Dedupe, ev.DedupeFor) {
		return
	}
	prefs := s.loadPrefs()
	sel, known := prefs.Events[ev.Kind]
	if !known {
		sel = chanSel{Panel: true, Webhook: true, Email: true}
	}
	hook, _ := s.st.GetSetting(notifyKey)
	mail, haveMail := s.loadEmail()
	wantHook := sel.Webhook && hook != ""
	wantMail := sel.Email && haveMail
	quiet := (wantHook || wantMail) && prefs.Quiet.inQuiet(time.Now()) && !(ev.Level == "crit" && prefs.Quiet.CriticalBypass)

	var id int64
	if sel.Panel {
		d := ""
		if quiet {
			d = "quiet"
		}
		id, _ = s.st.AddNotification(store.Notification{Kind: ev.Kind, Level: ev.Level, Title: ev.Title, Body: ev.Body, Site: ev.Site, Delivered: d}, ev.Dedupe)
	}
	if quiet || (!wantHook && !wantMail) {
		return
	}
	text := ev.Title
	if ev.Body != "" {
		text += ": " + ev.Body
	}
	s.notifyWG.Add(1)
	go func() {
		defer s.notifyWG.Done()
		notifySem <- struct{}{} // at most notifyParallel sends at once; the 40 s limit starts when this one's turn comes
		defer func() { <-notifySem }()
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		var done []string
		if wantHook {
			if err := s.postWebhook(ctx, hook, "bektOS: "+text); err != nil {
				s.st.Audit("bildirim", "notify.failed", "webhook: "+err.Error())
				done = append(done, "webhook_failed")
			} else {
				done = append(done, "webhook")
			}
		}
		if wantMail {
			if err := s.sendMail(ctx, mail, "[bektOS] "+ev.Title, mailBody(ev)); err != nil {
				s.st.Audit("bildirim", "notify.failed", "e-posta: "+err.Error())
				done = append(done, "email_failed")
			} else {
				done = append(done, "email")
			}
		}
		if id > 0 {
			s.st.SetNotificationDelivered(id, strings.Join(done, ","))
		}
	}()
}

// dedupeHit: anahtar son d içinde görüldüyse true; değilse anahtarı işaretler. Bellekteki işaret panelde gösterilmeyen
// olaylar içindir; panel satırı varsa yeniden başlatmadan sonra da tekrar önlenir.
func (s *Server) dedupeHit(key string, d time.Duration) bool {
	s.dedupeMu.Lock()
	defer s.dedupeMu.Unlock()
	if s.dedupeSeen == nil {
		s.dedupeSeen = map[string]time.Time{}
	}
	now := time.Now()
	for k, t := range s.dedupeSeen {
		if now.Sub(t) > 48*time.Hour {
			delete(s.dedupeSeen, k)
		}
	}
	if t, ok := s.dedupeSeen[key]; ok && now.Sub(t) < d {
		return true
	}
	if s.st.RecentNotification(key, now.Add(-d)) {
		return true
	}
	s.dedupeSeen[key] = now
	return false
}

func mailBody(ev Event) string {
	var b strings.Builder
	b.WriteString(ev.Title + "\n")
	if ev.Body != "" {
		b.WriteString("\n" + ev.Body + "\n")
	}
	if ev.Site != "" {
		b.WriteString("\nSite: " + ev.Site + "\n")
	}
	b.WriteString("\nSeviye: " + ev.Level + "\nZaman: " + time.Now().Format(time.RFC1123Z) + "\n\n-- \nbektOS bildirimleri (Panel > Bildirimler'den olayları ve kanalları ayarlayabilirsiniz)\n")
	return b.String()
}
