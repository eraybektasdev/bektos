package api

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/cloudflare"
)

const (
	dnsTokenKey = "cf_token"
	dnsIPKey    = "server_ip"
)

func (s *Server) cf() *cloudflare.Client {
	tok, _ := s.st.GetSetting(dnsTokenKey)
	if tok == "" {
		return nil
	}
	c := cloudflare.New(tok)
	if s.cfBase != "" {
		c.Base = s.cfBase
	}
	return c
}

func dnsCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return dnsCtxFor(r, 20*time.Second)
}

func dnsCtxFor(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

func (s *Server) dnsStatus(w http.ResponseWriter, r *http.Request) {
	tok, _ := s.st.GetSetting(dnsTokenKey)
	ip, _ := s.st.GetSetting(dnsIPKey)
	writeJSON(w, 200, map[string]any{"configured": tok != "", "server_ip": ip})
}

func (s *Server) dnsSet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Token    string `json:"token"`
		ServerIP string `json:"server_ip"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.ServerIP != "" && net.ParseIP(b.ServerIP) == nil {
		writeErr(w, 400, "sunucu IP adresi geçersiz")
		return
	}
	if b.Token == "" { // only the IP is being changed
		if b.ServerIP == "" || s.cf() == nil {
			writeErr(w, 400, "API anahtarı gerekli")
			return
		}
	} else {
		if len(b.Token) > 200 || strings.ContainsAny(b.Token, " \r\n\t") {
			writeErr(w, 400, "API anahtarı geçersiz")
			return
		}
		c := cloudflare.New(b.Token)
		if s.cfBase != "" {
			c.Base = s.cfBase
		}
		ctx, cancel := dnsCtx(r)
		defer cancel()
		if err := c.Verify(ctx); err != nil {
			writeErr(w, 400, "anahtar doğrulanamadı, kaydedilmedi: "+err.Error())
			return
		}
		_ = s.st.SetSetting(dnsTokenKey, b.Token)
	}
	if b.ServerIP != "" {
		_ = s.st.SetSetting(dnsIPKey, b.ServerIP)
	}
	s.audit(r, "dns.set", "")
	s.dnsStatus(w, r)
}

func (s *Server) dnsClear(w http.ResponseWriter, r *http.Request) {
	_ = s.st.DeleteSetting(dnsTokenKey)
	s.audit(r, "dns.clear", "")
	s.dnsStatus(w, r)
}

func (s *Server) dnsZones(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	if c == nil {
		writeErr(w, 400, "Cloudflare bağlı değil")
		return
	}
	ctx, cancel := dnsCtx(r)
	defer cancel()
	z, err := c.Zones(ctx)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	if z == nil {
		z = []cloudflare.Zone{}
	}
	writeJSON(w, 200, z)
}

func (s *Server) dnsRecords(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	if c == nil {
		writeErr(w, 400, "Cloudflare bağlı değil")
		return
	}
	ctx, cancel := dnsCtx(r)
	defer cancel()
	recs, err := c.Records(ctx, r.PathValue("zone"))
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	if recs == nil {
		recs = []cloudflare.Record{}
	}
	writeJSON(w, 200, recs)
}

func (s *Server) dnsAdd(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	if c == nil {
		writeErr(w, 400, "Cloudflare bağlı değil")
		return
	}
	var rec cloudflare.Record
	if err := decode(r, &rec); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	rec.ID = ""
	if err := rec.Check(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := dnsCtx(r)
	defer cancel()
	out, err := c.Create(ctx, r.PathValue("zone"), rec)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "dns.add", rec.Type+" "+rec.Name)
	writeJSON(w, 200, out)
}

func (s *Server) dnsDelete(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	if c == nil {
		writeErr(w, 400, "Cloudflare bağlı değil")
		return
	}
	ctx, cancel := dnsCtx(r)
	defer cancel()
	if err := c.Delete(ctx, r.PathValue("zone"), r.PathValue("id")); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "dns.delete", r.PathValue("id"))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// dnsPoint makes <domain> and www.<domain> resolve to this server (A records, no proxy,
// so Caddy can obtain the certificate). Existing A records of those names are updated.
func (s *Server) dnsPoint(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	ip, _ := s.st.GetSetting(dnsIPKey)
	if c == nil || ip == "" {
		writeErr(w, 400, "önce Cloudflare anahtarını ve sunucu IP adresini girin")
		return
	}
	var b struct {
		Domain string `json:"domain"`
	}
	if err := decode(r, &b); err != nil || b.Domain == "" {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	dom := strings.ToLower(b.Domain)
	ctx, cancel := dnsCtx(r)
	defer cancel()
	zones, err := c.Zones(ctx)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	var zone *cloudflare.Zone
	for i, z := range zones {
		if (dom == z.Name || strings.HasSuffix(dom, "."+z.Name)) && (zone == nil || len(z.Name) > len(zone.Name)) {
			zone = &zones[i]
		}
	}
	if zone == nil {
		writeErr(w, 404, "bu alan adı Cloudflare hesabınızda yok")
		return
	}
	existing, err := c.Records(ctx, zone.ID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	typ := "A"
	if strings.Contains(ip, ":") {
		typ = "AAAA"
	}
	var steps []string
	for _, name := range []string{dom, "www." + dom} {
		want := cloudflare.Record{Type: typ, Name: name, Content: ip, TTL: 1}
		var found *cloudflare.Record
		for i, e := range existing {
			if e.Name == name && (e.Type == "A" || e.Type == "AAAA" || e.Type == "CNAME") {
				found = &existing[i]
				break
			}
		}
		switch {
		case found == nil:
			_, err = c.Create(ctx, zone.ID, want)
			steps = append(steps, name+" için kayıt eklendi")
		case found.Type == typ && found.Content == ip && !found.Proxied:
			steps = append(steps, name+" zaten doğru")
		default:
			_, err = c.Update(ctx, zone.ID, found.ID, want)
			steps = append(steps, name+" kaydı güncellendi")
		}
		if err != nil {
			writeErr(w, 400, name+": "+err.Error())
			return
		}
	}
	s.audit(r, "dns.point", dom+" → "+ip)
	writeJSON(w, 200, map[string]any{"steps": steps})
}
