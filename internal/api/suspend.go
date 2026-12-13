package api

import (
	"net/http"
	"strings"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

const maxSuspendReason = 200

// adminOrToken: oturumda yalnızca yönetici; API token'ı ile (MCP, WHMCS gibi otomasyon) yalnızca auth'un izin verdiği
// token'lar gelir (salt okunur token POST yapamaz, özel token'da sites:write gerekir). Müşteri ve izleyici asla.
func (s *Server) adminOrToken(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(scopeKey{}) == nil && !s.requireAdmin(w, r) {
			return
		}
		h(w, r)
	})
}

// siteSuspend askıya alır: Caddy 503 sayfası döner, PHP havuzu / uygulama servisi durur, cron ve yedek atlanır.
// Yalnızca yönetici oturumu; müşteri kendi sitesini askıya alamaz. Askıda de olsa veri silinmez.
func (s *Server) siteSuspend(w http.ResponseWriter, r *http.Request) { s.suspendToggle(w, r, true) }

// siteResume askıdaki siteyi eski haline getirir.
func (s *Server) siteResume(w http.ResponseWriter, r *http.Request) { s.suspendToggle(w, r, false) }

func (s *Server) suspendToggle(w http.ResponseWriter, r *http.Request, on bool) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &b); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
	}
	reason := strings.TrimSpace(b.Reason)
	if len([]rune(reason)) > maxSuspendReason {
		writeErr(w, 400, "neden en fazla 200 karakter olabilir")
		return
	}
	reason = strings.Map(func(c rune) rune {
		if c < 32 || c == 127 {
			return ' '
		}
		return c
	}, reason)
	op, name, status := "suspend.off", "site.resume", "active"
	if on {
		op, name, status = "suspend.on", "site.suspend", "suspended"
	}
	// provision / yedekleme ile yarışmasın
	res, err := func() (sites.ExtResult, error) {
		s.createMu.Lock()
		defer s.createMu.Unlock() // released even if the provisioner panics
		return s.prov.Ext(sites.ExtOp{Op: op, Domain: site.Domain})
	}()
	if err != nil {
		s.audit(r, name+".failed", site.Domain)
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.st.SetSiteStatus(site.ID, status); err != nil {
		writeErr(w, 500, "durum kaydedilemedi")
		return
	}
	detail := site.Domain
	if reason != "" && on {
		detail += ": " + reason
	}
	s.audit(r, name, detail)
	updated, uerr := s.st.SiteByID(site.ID)
	if uerr != nil {
		updated = &store.Site{}
		*updated = *site
		updated.Status = status
	}
	steps := res.Steps
	if steps == nil {
		steps = []string{}
	}
	writeJSON(w, 200, map[string]any{"site": updated, "steps": steps})
}
