package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Git push → automatic deploy. Each Next.js/Node site can have a secret; the Git host signs the push
// payload with it (GitHub: X-Hub-Signature-256) or sends it as a token header (GitLab: X-Gitlab-Token).
func hookKey(id int64) string { return "hook_" + strconv.FormatInt(id, 10) }

func (s *Server) hookStatus(w http.ResponseWriter, r *http.Request) {
	site := s.appSite(w, r)
	if site == nil {
		return
	}
	sec, _ := s.st.GetSetting(hookKey(site.ID))
	writeJSON(w, 200, map[string]any{"enabled": sec != "", "path": "/api/v1/hooks/deploy/" + strconv.FormatInt(site.ID, 10), "branch": site.Branch})
}

// hookEnable returns the secret once; it is not shown again.
func (s *Server) hookEnable(w http.ResponseWriter, r *http.Request) {
	site := s.appSite(w, r)
	if site == nil {
		return
	}
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return
	}
	sec := newToken()
	if err := s.st.SetSetting(hookKey(site.ID), sec); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.audit(r, "hook.enable", site.Domain)
	writeJSON(w, 200, map[string]any{"enabled": true, "secret": sec, "path": "/api/v1/hooks/deploy/" + strconv.FormatInt(site.ID, 10), "branch": site.Branch})
}

func (s *Server) hookDisable(w http.ResponseWriter, r *http.Request) {
	site := s.appSite(w, r)
	if site == nil {
		return
	}
	_ = s.st.DeleteSetting(hookKey(site.ID))
	s.audit(r, "hook.disable", site.Domain)
	writeJSON(w, 200, map[string]any{"enabled": false})
}

// hookDeploy is public (no session); everything depends on the secret.
func (s *Server) hookDeploy(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if s.rateLimited(ip) {
		writeErr(w, 429, "çok fazla deneme")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 404, "bulunamadı")
		return
	}
	sec, _ := s.st.GetSetting(hookKey(id))
	site, serr := s.st.SiteByID(id)
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if sec == "" || serr != nil || (site.Kind != "nextjs" && site.Kind != "node") || !hookAuthentic(r, body, sec) {
		s.recordFail(ip)
		writeErr(w, 404, "bulunamadı") // same answer for unknown site, disabled hook and bad secret
		return
	}
	if site.Status == "suspended" {
		writeErr(w, 404, "bulunamadı") // askıdaki siteye dağıtım yapılmaz; sır doğru olsa da aynı yanıt
		return
	}
	var p struct {
		Ref string `json:"ref"`
	}
	_ = json.Unmarshal(body, &p)
	if p.Ref != "" && site.Branch != "" && p.Ref != "refs/heads/"+site.Branch {
		writeJSON(w, 202, map[string]string{"status": "ignored", "reason": "başka bir dala push"})
		return
	}
	req := sites.Request{Domain: site.Domain, Kind: site.Kind, Port: site.Port, RepoURL: site.RepoURL, Branch: site.Branch}
	hookIP := s.clientIP(r)
	go func() {
		s.createMu.Lock()
		defer s.createMu.Unlock()
		if _, err := s.prov.Deploy(req); err != nil {
			s.st.AuditIP("webhook", "site.deploy.failed", site.Domain, hookIP)
			return
		}
		s.st.AuditIP("webhook", "site.deploy", site.Domain, hookIP)
	}()
	writeJSON(w, 202, map[string]string{"status": "deploying"})
}

func hookAuthentic(r *http.Request, body []byte, secret string) bool {
	if sig := r.Header.Get("X-Hub-Signature-256"); strings.HasPrefix(sig, "sha256=") {
		m := hmac.New(sha256.New, []byte(secret))
		m.Write(body)
		want := hex.EncodeToString(m.Sum(nil))
		return subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(sig, "sha256=")), []byte(want)) == 1
	}
	for _, h := range []string{"X-Gitlab-Token", "X-Bektos-Token"} {
		if t := r.Header.Get(h); t != "" {
			return subtle.ConstantTimeCompare([]byte(t), []byte(secret)) == 1
		}
	}
	return false
}
