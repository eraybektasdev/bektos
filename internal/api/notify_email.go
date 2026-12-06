package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// E-posta kanalı: panelin kendi SMTP istemcisi. İki kip: "local" (bu sunucunun Postfix'i, 127.0.0.1:25, kimliksiz) ya da
// harici bir SMTP sunucusu (STARTTLS/TLS + isteğe bağlı kullanıcı/parola). Parola yalnızca yazılır, bir daha gösterilmez.
const (
	notifyEmailKey = "notify_email"
	maxMailTo      = 5
)

type emailCfg struct {
	Local    bool     `json:"local"`
	Host     string   `json:"host,omitempty"`
	Port     int      `json:"port,omitempty"`
	Security string   `json:"security,omitempty"` // starttls | tls | none
	Username string   `json:"username,omitempty"`
	Password string   `json:"password,omitempty"`
	From     string   `json:"from"`
	To       []string `json:"to"`
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// loadEmail kayıtlı e-posta ayarını döndürür; ayar yoksa ok=false.
func (s *Server) loadEmail() (emailCfg, bool) {
	raw, err := s.st.GetSetting(notifyEmailKey)
	if err != nil || raw == "" {
		return emailCfg{}, false
	}
	var c emailCfg
	if json.Unmarshal([]byte(raw), &c) != nil || len(c.To) == 0 || c.From == "" {
		return emailCfg{}, false
	}
	return c, true
}

func cleanAddr(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 254 || strings.ContainsAny(v, "\r\n<>,;\"") {
		return "", fmt.Errorf("e-posta adresi geçersiz: %q", clip(v, 60))
	}
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v {
		return "", fmt.Errorf("e-posta adresi geçersiz: %q", clip(v, 60))
	}
	return v, nil
}

// validateEmail girdiyi doğrular ve temizlenmiş kopyayı döndürür. allowLocal yalnızca testlerde iç ağ adreslerine izin verir.
func validateEmail(in emailCfg, allowLocal bool) (emailCfg, error) {
	var out emailCfg
	var err error
	if out.From, err = cleanAddr(in.From); err != nil {
		return out, fmt.Errorf("gönderen: %v", err)
	}
	if len(in.To) == 0 || len(in.To) > maxMailTo {
		return out, fmt.Errorf("alıcı sayısı 1-%d olmalı", maxMailTo)
	}
	seen := map[string]bool{}
	for _, t := range in.To {
		a, err := cleanAddr(t)
		if err != nil {
			return out, fmt.Errorf("alıcı: %v", err)
		}
		if k := strings.ToLower(a); !seen[k] {
			seen[k] = true
			out.To = append(out.To, a)
		}
	}
	if in.Local {
		out.Local = true
		return out, nil
	}
	in.Host = strings.TrimSpace(in.Host)
	if !hostRe.MatchString(in.Host) {
		return out, fmt.Errorf("SMTP sunucu adı geçersiz")
	}
	if in.Port < 1 || in.Port > 65535 {
		return out, fmt.Errorf("SMTP kapı numarası 1-65535 olmalı")
	}
	switch in.Security {
	case "starttls", "tls", "none":
	default:
		return out, fmt.Errorf("güvenlik starttls, tls ya da none olmalı")
	}
	if len(in.Username) > 200 || len(in.Password) > 200 || strings.ContainsAny(in.Username, "\r\n\x00") || strings.ContainsAny(in.Password, "\r\n\x00") {
		return out, fmt.Errorf("kullanıcı adı ya da parola geçersiz")
	}
	if (in.Username != "") != (in.Password != "") {
		return out, fmt.Errorf("kullanıcı adı ve parola birlikte verilmeli (kimliksiz için ikisini de boş bırakın)")
	}
	if in.Username != "" && in.Security == "none" && !allowLocal {
		return out, fmt.Errorf("şifresiz bağlantıda kullanıcı/parola gönderilmez; STARTTLS ya da TLS seçin")
	}
	out.Host, out.Port, out.Security, out.Username, out.Password = in.Host, in.Port, in.Security, in.Username, in.Password
	return out, nil
}

func (s *Server) smtpDialer(c emailCfg) *net.Dialer {
	return &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		if c.Local || s.notifyAllowLocal {
			return nil
		}
		h, _, _ := net.SplitHostPort(address)
		ip := net.ParseIP(h)
		if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("iç ağ adreslerine e-posta gönderilmez")
		}
		return nil
	}}
}

func msgID(from string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	dom := "bektos.local"
	if i := strings.LastIndex(from, "@"); i >= 0 {
		dom = from[i+1:]
	}
	return "<" + hex.EncodeToString(b) + "@" + dom + ">"
}

// buildMessage RFC 5322 iletisi üretir: başlıklar doğrulanmış adreslerden, konu Q-kodlu; gövde quoted-printable.
func buildMessage(c emailCfg, subject, body string) []byte {
	subject = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, subject)
	var b strings.Builder
	b.WriteString("From: " + c.From + "\r\n")
	b.WriteString("To: " + strings.Join(c.To, ", ") + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + msgID(c.From) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\nAuto-Submitted: auto-generated\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(body, "\r\n", "\n")))
	_ = qp.Close()
	return []byte(b.String())
}

// sendMail iletiyi ayarlı SMTP sunucusu üzerinden gönderir (en çok ~30 sn).
func (s *Server) sendMail(ctx context.Context, c emailCfg, subject, body string) error {
	host, port, sec := c.Host, c.Port, c.Security
	if c.Local {
		host, port, sec = "127.0.0.1", 25, "none"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	d := s.smtpDialer(c)
	var conn net.Conn
	var err error
	if sec == "tls" {
		conn, err = (&tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("SMTP sunucusuna bağlanılamadı: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("SMTP karşılama hatası: %v", err)
	}
	defer cl.Close()
	if sec == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return fmt.Errorf("sunucu STARTTLS desteklemiyor")
		}
		if err := cl.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("STARTTLS başarısız: %v", err)
		}
	}
	if c.Username != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.Username, c.Password, host)); err != nil {
			return fmt.Errorf("SMTP kimlik doğrulaması başarısız: %s", strings.ReplaceAll(err.Error(), c.Password, "***"))
		}
	}
	if err := cl.Mail(c.From); err != nil {
		return fmt.Errorf("gönderen reddedildi: %v", err)
	}
	for _, t := range c.To {
		if err := cl.Rcpt(t); err != nil {
			return fmt.Errorf("alıcı reddedildi (%s): %v", t, err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA hatası: %v", err)
	}
	if _, err := w.Write(buildMessage(c, subject, body)); err != nil {
		return fmt.Errorf("ileti yazılamadı: %v", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("ileti kabul edilmedi: %v", err)
	}
	_ = cl.Quit()
	return nil
}
