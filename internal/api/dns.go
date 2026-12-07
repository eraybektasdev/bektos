package api

import (
	"context"
	"errors"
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

// dnsErr carries the HTTP status a DNS automation failure should answer with.
type dnsErr struct {
	code int
	msg  string
}

func (e *dnsErr) Error() string { return e.msg }

func dnsFail(code int, msg string) error { return &dnsErr{code, msg} }

func dnsCode(err error) int {
	var d *dnsErr
	if errors.As(err, &d) {
		return d.code
	}
	return 400
}

// zoneFor: the Cloudflare zone (longest match) that holds name.
func zoneFor(zones []cloudflare.Zone, name string) *cloudflare.Zone {
	var zone *cloudflare.Zone
	for i, z := range zones {
		if (name == z.Name || strings.HasSuffix(name, "."+z.Name)) && (zone == nil || len(z.Name) > len(zone.Name)) {
			zone = &zones[i]
		}
	}
	return zone
}

// pointDNS makes every name resolve to this server (A/AAAA records, no proxy, so Caddy can obtain the certificate).
// Existing A/AAAA/CNAME records of those names are updated. Names may belong to different zones.
func (s *Server) pointDNS(ctx context.Context, names ...string) ([]string, error) {
	c := s.cf()
	ip, _ := s.st.GetSetting(dnsIPKey)
	if c == nil || ip == "" {
		return nil, dnsFail(400, "önce Cloudflare anahtarını ve sunucu IP adresini girin")
	}
	zones, err := c.Zones(ctx)
	if err != nil {
		return nil, dnsFail(502, err.Error())
	}
	typ := "A"
	if strings.Contains(ip, ":") {
		typ = "AAAA"
	}
	recs := map[string][]cloudflare.Record{}
	var steps []string
	for _, name := range names {
		zone := zoneFor(zones, name)
		if zone == nil {
			return steps, dnsFail(404, "bu alan adı Cloudflare hesabınızda yok")
		}
		existing, ok := recs[zone.ID]
		if !ok {
			if existing, err = c.Records(ctx, zone.ID); err != nil {
				return steps, dnsFail(502, err.Error())
			}
			recs[zone.ID] = existing
		}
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
			return steps, dnsFail(400, name+": "+err.Error())
		}
	}
	return steps, nil
}

// unpointDNS removes the A/AAAA records of names that point at this server. Records that point elsewhere (and every
// other record type) are left alone; the steps say so.
func (s *Server) unpointDNS(ctx context.Context, names ...string) ([]string, error) {
	c := s.cf()
	ip, _ := s.st.GetSetting(dnsIPKey)
	if c == nil || ip == "" {
		return nil, dnsFail(400, "önce Cloudflare anahtarını ve sunucu IP adresini girin")
	}
	zones, err := c.Zones(ctx)
	if err != nil {
		return nil, dnsFail(502, err.Error())
	}
	recs := map[string][]cloudflare.Record{}
	var steps []string
	for _, name := range names {
		zone := zoneFor(zones, name)
		if zone == nil {
			steps = append(steps, name+": Cloudflare hesabınızda yok, DNS'e dokunulmadı")
			continue
		}
		existing, ok := recs[zone.ID]
		if !ok {
			if existing, err = c.Records(ctx, zone.ID); err != nil {
				return steps, dnsFail(502, err.Error())
			}
			recs[zone.ID] = existing
		}
		n := 0
		for _, e := range existing {
			if e.Name != name || (e.Type != "A" && e.Type != "AAAA") {
				continue
			}
			if !dnsSameContent(e.Type, e.Content, ip) {
				steps = append(steps, name+": "+e.Type+" kaydı başka bir adrese işaret ediyor, dokunulmadı")
				continue
			}
			if err := c.Delete(ctx, zone.ID, e.ID); err != nil {
				return steps, dnsFail(400, name+": "+err.Error())
			}
			n++
			steps = append(steps, name+" için "+e.Type+" kaydı silindi")
		}
		if n == 0 && len(steps) == 0 {
			steps = append(steps, name+": silinecek kayıt yok")
		}
	}
	return steps, nil
}

// dnsPoint makes <domain> and www.<domain> resolve to this server (see pointDNS).
func (s *Server) dnsPoint(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Domain string `json:"domain"`
	}
	ip, _ := s.st.GetSetting(dnsIPKey)
	if s.cf() == nil || ip == "" {
		writeErr(w, 400, "önce Cloudflare anahtarını ve sunucu IP adresini girin")
		return
	}
	if err := decode(r, &b); err != nil || b.Domain == "" {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	dom := strings.ToLower(b.Domain)
	ctx, cancel := dnsCtx(r)
	defer cancel()
	steps, err := s.pointDNS(ctx, dom, "www."+dom)
	if err != nil {
		writeErr(w, dnsCode(err), err.Error())
		return
	}
	s.audit(r, "dns.point", dom+" → "+ip)
	writeJSON(w, 200, map[string]any{"steps": steps})
}
