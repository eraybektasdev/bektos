package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/store"
)

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListTokens()
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, l)
}

// createToken returns the secret exactly once; only its hash is stored.
func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name  string            `json:"name"`
		Scope string            `json:"scope"`
		Perms map[string]string `json:"perms"`
		Sites []int64           `json:"sites"` // verilirse token yalnızca bu sitelere erişir
		// ExpiresAt (RFC 3339, gelecekte) verilirse token o andan sonra 401 döner; AllowedIPs verilirse (IP/CIDR) yalnızca
		// bu adreslerden kullanılabilir. İkisi de boşsa/yoksa sınır yok.
		ExpiresAt  string   `json:"expires_at"`
		AllowedIPs []string `json:"allowed_ips"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Scope == "" {
		b.Scope = "read"
	}
	if b.Name == "" || len(b.Name) > 60 {
		writeErr(w, 400, "token adı gerekli (en fazla 60 karakter)")
		return
	}
	if b.Scope != "read" && b.Scope != "full" && b.Scope != "custom" {
		writeErr(w, 400, "scope read, full veya custom olmalı")
		return
	}
	if b.Scope == "custom" {
		p, err := normalizePerms(b.Perms)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		b.Perms = p
	} else {
		b.Perms = nil
	}
	if b.Sites != nil {
		if len(b.Sites) == 0 {
			writeErr(w, 400, "en az bir site seçin")
			return
		}
		if len(b.Sites) > 200 {
			writeErr(w, 400, "en fazla 200 site seçilebilir")
			return
		}
		uniq := []int64{}
		for _, id := range b.Sites {
			if _, err := s.st.SiteByID(id); err != nil {
				writeErr(w, 400, "geçersiz site: "+strconv.FormatInt(id, 10))
				return
			}
			if !containsID(uniq, id) {
				uniq = append(uniq, id)
			}
		}
		b.Sites = uniq
	}
	var expUnix int64
	if strings.TrimSpace(b.ExpiresAt) != "" {
		var err error
		if expUnix, err = parseExpiry(b.ExpiresAt, time.Now()); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	ips, err := normalizeIPList(b.AllowedIPs)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	secret := "bk_" + newToken()
	t, err := s.st.CreateToken(b.Name, hashToken(secret), b.Scope)
	if err != nil {
		writeErr(w, 500, "token oluşturulamadı")
		return
	}
	if b.Scope == "custom" {
		if err := s.st.SetTokenPerms(t.ID, b.Perms); err != nil {
			_ = s.st.DeleteToken(t.ID)
			writeErr(w, 500, "token oluşturulamadı")
			return
		}
		t.Perms = b.Perms
	}
	if b.Sites != nil {
		if err := s.st.SetTokenSites(t.ID, b.Sites); err != nil {
			_ = s.st.DeleteToken(t.ID)
			writeErr(w, 500, "token oluşturulamadı")
			return
		}
		t.SiteScoped, t.Sites = true, b.Sites
	}
	if expUnix > 0 || len(ips) > 0 {
		if err := s.st.UpdateToken(t.ID, store.TokenUpdate{ExpiresUnix: &expUnix, IPs: &ips}); err != nil {
			_ = s.st.DeleteToken(t.ID)
			writeErr(w, 500, "token oluşturulamadı")
			return
		}
		if nt, err := s.st.TokenByID(t.ID); err == nil {
			t.Expires, t.AllowedIPs = nt.Expires, nt.AllowedIPs
		}
	}
	extra := ""
	if expUnix > 0 {
		extra += " expires=" + time.Unix(expUnix, 0).UTC().Format(time.RFC3339)
	}
	if len(ips) > 0 {
		extra += " ips=" + ipSummary(ips)
	}
	s.audit(r, "token.create", b.Name+" ("+b.Scope+")"+permSummary(b.Perms)+siteSummary(b.Sites)+extra)
	writeJSON(w, 201, map[string]any{"token": secret, "info": t})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return
	}
	_ = s.st.DeleteToken(id)
	s.audit(r, "token.delete", strconv.FormatInt(id, 10))
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

func siteSummary(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	var out []string
	for _, id := range ids {
		out = append(out, strconv.FormatInt(id, 10))
	}
	return " sites=" + strings.Join(out, ",")
}

func permSummary(p map[string]string) string {
	var out []string
	for _, k := range permResources {
		if v := p[k]; v == "read" || v == "write" {
			out = append(out, k+"="+v)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " " + strings.Join(out, ",")
}
