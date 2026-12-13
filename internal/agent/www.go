package agent

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

// www vhost'u: her sitenin Caddy dosyası "www.<alan> { redir ... }" bloğuyla başlar. Caddy bu blok için de
// genel sertifika ister; www'nin DNS kaydı yoksa ACME sürekli NXDOMAIN ile başarısız olur (gürültülü hata).
// Karar (docs/www-vhost.md): yeni üretilen vhost'ta www adı DNS'te KESİN olarak yoksa (NXDOMAIN) bu blok yazılmaz.
// Çözümleyici hatası/zaman aşımı, çözümleyici tanımsız olması, yerel adlar ve kayıt var olması durumunda
// davranış eskisi gibidir (blok yazılır). "tls internal" ya da on-demand kullanılmaz.

// wwwLookupTimeout: yeni site oluşturmayı geciktirmemek için kısa tutulur.
const wwwLookupTimeout = 3 * time.Second

// localHostName: gerçek DNS'e sorulmayacak adlar (e2e testleri *.localhost kullanır).
func localHostName(d string) bool {
	d = strings.TrimSuffix(strings.ToLower(d), ".")
	if !strings.Contains(d, ".") {
		return true
	}
	for _, s := range []string{".localhost", ".test", ".local", ".internal", ".invalid", ".example"} {
		if strings.HasSuffix(d, s) {
			return true
		}
	}
	return false
}

// wwwMissing: "www.<domain>" DNS'te kesin olarak yok mu (NXDOMAIN / kayıt yok)? Belirsizse false.
func (l *Linux) wwwMissing(ctx context.Context, domain string) bool {
	if l.LookupHost == nil || localHostName(domain) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, wwwLookupTimeout)
	defer cancel()
	_, err := l.LookupHost(ctx, "www."+domain)
	if err == nil {
		return false // kayıt var: blok korunur
	}
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

// withoutWWWBlock: vhost'un başındaki "www.<domain> { ... }" bloğunu (ve ardındaki boş satırları) kaldırır.
// Blok yoksa ya da biçim beklenenden farklıysa içeriği olduğu gibi döndürür.
func withoutWWWBlock(conf, domain string) string {
	head := "www." + domain + " {\n"
	i := strings.Index(conf, head)
	if i < 0 || (i > 0 && conf[i-1] != '\n') {
		return conf
	}
	rest := conf[i+len(head):]
	j := strings.Index(rest, "\n}\n")
	if j < 0 || strings.Contains(rest[:j], " {\n") {
		return conf
	}
	tail := strings.TrimLeft(rest[j+len("\n}\n"):], "\n")
	return conf[:i] + tail
}

// maybeWWW: www adı DNS'te kesin yoksa www yönlendirme bloğunu çıkarır.
func (l *Linux) maybeWWW(ctx context.Context, conf, domain string) string {
	if !strings.Contains(conf, "www."+domain+" {\n") || !l.wwwMissing(ctx, domain) {
		return conf
	}
	return withoutWWWBlock(conf, domain)
}
