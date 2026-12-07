package api

import (
	"net/http"
	"strings"

	"github.com/bektos/bektos/internal/cloudflare"
	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) mailDo(w http.ResponseWriter, r *http.Request, op sites.MailOp, audit string) {
	res, err := s.prov.Mail(op)
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", op.Op+" "+op.Domain+" "+op.Local)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.audit(r, audit, op.Domain+" "+op.Local+" "+op.Hostname) // never the password
	}
	ip, _ := s.st.GetSetting(dnsIPKey)
	for i := range res.Domains {
		for j := range res.Domains[i].Records {
			if rec := &res.Domains[i].Records[j]; rec.Type == "A" && rec.Content == "" {
				rec.Content = ip
			}
		}
	}
	writeJSON(w, 200, res)
}

func (s *Server) mailStatus(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "status"}, "")
}

func (s *Server) mailSetup(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Hostname string `json:"hostname"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.mailDo(w, r, sites.MailOp{Op: "setup", Hostname: b.Hostname}, "mail.setup")
}

func (s *Server) mailDomainAdd(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Domain string `json:"domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.mailDo(w, r, sites.MailOp{Op: "domain_add", Domain: b.Domain}, "mail.domain.add")
}

func (s *Server) mailDomainDel(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "domain_del", Domain: r.PathValue("domain")}, "mail.domain.delete")
}

type mailBoxReq struct {
	Domain   string `json:"domain"`
	Local    string `json:"local"`
	Password string `json:"password"`
	QuotaMB  int    `json:"quota_mb"` // yalnız oluştururken (0 = sınırsız); sonradan PUT /mail/boxes/quota
}

func (s *Server) mailBox(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var b mailBoxReq
		if err := decode(r, &b); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
		s.mailDo(w, r, sites.MailOp{Op: op, Domain: b.Domain, Local: b.Local, Password: b.Password, QuotaMB: b.QuotaMB}, "mail.box."+strings.TrimPrefix(op, "box_"))
	}
}

func (s *Server) mailBoxDel(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "box_del", Domain: r.PathValue("domain"), Local: r.PathValue("local")}, "mail.box.delete")
}

func (s *Server) mailAliasAdd(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Domain string `json:"domain"`
		Local  string `json:"local"`
		Dest   string `json:"dest"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.mailDo(w, r, sites.MailOp{Op: "alias_add", Domain: b.Domain, Local: b.Local, Dest: b.Dest}, "mail.alias.add")
}

func (s *Server) mailAliasDel(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "alias_del", Domain: r.PathValue("domain"), Local: r.PathValue("local")}, "mail.alias.delete")
}

// mailDNS writes the domain's mail records (MX, SPF, DKIM, DMARC, host A) to Cloudflare; records that
// already exist with the same type, name and content are left alone.
func (s *Server) mailDNS(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	ip, _ := s.st.GetSetting(dnsIPKey)
	if c == nil {
		writeErr(w, 400, "önce Alan adı / DNS sayfasından Cloudflare'i bağlayın")
		return
	}
	var b struct {
		Domain string `json:"domain"`
	}
	if err := decode(r, &b); err != nil || b.Domain == "" {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	res, err := s.prov.Mail(sites.MailOp{Op: "status"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var dom *sites.MailDomain
	for i := range res.Domains {
		if res.Domains[i].Name == strings.ToLower(b.Domain) {
			dom = &res.Domains[i]
		}
	}
	if dom == nil {
		writeErr(w, 404, "bu alan adı posta sunucusunda ekli değil")
		return
	}
	ctx, cancel := dnsCtx(r)
	defer cancel()
	zones, err := c.Zones(ctx)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	var zone *cloudflare.Zone
	for i, z := range zones {
		if (dom.Name == z.Name || strings.HasSuffix(dom.Name, "."+z.Name)) && (zone == nil || len(z.Name) > len(zone.Name)) {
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
	var steps []string
	for _, rec := range dom.Records {
		if rec.Type == "A" {
			if ip == "" {
				steps = append(steps, rec.Name+" atlandı: sunucu IP adresi girilmemiş")
				continue
			}
			rec.Content = ip
		}
		dup, other := false, false
		for _, e := range existing {
			if e.Type == rec.Type && e.Name == rec.Name && strings.Trim(e.Content, `"`) == rec.Content {
				dup = true
			}
			if e.Type == "TXT" && rec.Type == "TXT" && e.Name == rec.Name && singleTXT(rec.Content) != "" &&
				strings.HasPrefix(strings.ToLower(strings.Trim(e.Content, `"`)), singleTXT(rec.Content)) {
				other = true
			}
		}
		if dup {
			steps = append(steps, rec.Type+" "+rec.Name+" zaten var")
			continue
		}
		if other { // a second SPF/DMARC record would invalidate both
			steps = append(steps, rec.Type+" "+rec.Name+" eklenmedi: bu adda başka bir "+strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(singleTXT(rec.Content), "v="), "1"))+" kaydı var, ikincisi ikisini de geçersiz kılar; elle birleştirin")
			continue
		}
		nr := cloudflare.Record{Type: rec.Type, Name: rec.Name, Content: rec.Content, TTL: 1, Priority: rec.Priority}
		if err := nr.Check(); err != nil {
			steps = append(steps, rec.Type+" "+rec.Name+": "+err.Error())
			continue
		}
		if _, err := c.Create(ctx, zone.ID, nr); err != nil {
			steps = append(steps, rec.Type+" "+rec.Name+": "+err.Error())
			continue
		}
		steps = append(steps, rec.Type+" "+rec.Name+" eklendi")
	}
	s.audit(r, "mail.dns", dom.Name)
	writeJSON(w, 200, map[string]any{"steps": steps})
}

func (s *Server) mailWebmail(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if on {
			s.mailDo(w, r, sites.MailOp{Op: "webmail_enable"}, "mail.webmail.enable")
			return
		}
		s.mailDo(w, r, sites.MailOp{Op: "webmail_disable"}, "mail.webmail.disable")
	}
}

// singleTXT: bir alan adında yalnız bir tane olabilen TXT kaydının (SPF, DMARC) küçük harfli öneki; başka kayıt için "".
func singleTXT(content string) string {
	c := strings.ToLower(content)
	for _, p := range []string{"v=spf1", "v=dmarc1"} {
		if strings.HasPrefix(c, p) {
			return p
		}
	}
	return ""
}
