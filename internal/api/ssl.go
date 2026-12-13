package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const sslRetryEvery = 5 * time.Minute

var (
	sslRetryMu   sync.Mutex
	sslRetryLast = map[string]time.Time{}
)

// sslRetry: POST /sites/{id}/ssl/retry. Yalnızca yönetici oturumu. Aynı alan adı için 5 dakikada 1 (429).
func (s *Server) sslRetry(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return
	}
	// İsteğe bağlı {"domain": "..."}: sitenin kendi alan adı/takma adı; hız sınırı o alan adına göre tutulur.
	var body struct {
		Domain string `json:"domain"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	target := site.Domain
	if d := strings.ToLower(strings.TrimSpace(body.Domain)); d != "" && d != site.Domain && d != "www."+site.Domain {
		if !s.siteHasAlias(site.Domain, d) && !s.siteHasHost(site.Domain, d) {
			writeErr(w, 400, "alan adı bu siteye ait değil")
			return
		}
		target = d
	}
	key := fmt.Sprintf("%p|%s", s, target)
	sslRetryMu.Lock()
	if t, ok := sslRetryLast[key]; ok && time.Since(t) < sslRetryEvery {
		wait := int((sslRetryEvery - time.Since(t)).Seconds()) + 1
		sslRetryMu.Unlock()
		w.Header().Set("Retry-After", fmt.Sprint(wait))
		writeErr(w, 429, fmt.Sprintf("bu alan adı için en fazla 5 dakikada bir denenebilir; %d sn sonra tekrar deneyin", wait))
		return
	}
	sslRetryLast[key] = time.Now()
	sslRetryMu.Unlock()
	res, err := s.prov.Ext(sites.ExtOp{Op: "ssl.retry", Domain: site.Domain})
	if err != nil {
		// Aracıya hiçbir ACME isteği gitmedi/başarısız: kotayı tüketme.
		sslRetryMu.Lock()
		delete(sslRetryLast, key)
		sslRetryMu.Unlock()
		s.audit(r, "ssl.retry.failed", site.Domain)
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "ssl.retry", site.Domain)
	var cert sites.CertInfo
	_ = json.Unmarshal(res.Data, &cert)
	writeJSON(w, 200, map[string]any{"cert": cert, "steps": res.Steps})
}

// siteHasAlias: alan adı sitenin yönlendirme takma adları arasında mı.
func (s *Server) siteHasAlias(siteDomain, alias string) bool {
	res, err := s.prov.Ext(sites.ExtOp{Op: "domains.list", Domain: siteDomain})
	if err != nil {
		return false
	}
	var al []struct {
		Alias string `json:"alias"`
	}
	if json.Unmarshal(res.Data, &al) != nil {
		return false
	}
	for _, a := range al {
		if a.Alias == alias || "www."+a.Alias == alias {
			return true
		}
	}
	return false
}
