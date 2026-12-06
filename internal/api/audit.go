package api

import (
	"encoding/csv"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/store"
)

const (
	auditLegacyLimit  = 100    // sayfalama parametresi yokken (eski istemciler, MCP) dizi olarak dönen kayıt sayısı
	auditDefaultPer   = 50     // varsayılan sayfa boyutu
	auditMaxPer       = 500    // en büyük sayfa boyutu
	auditExportMax    = 100000 // CSV dışa aktarmada en çok satır
	auditDomainScan   = 100000 // alan adı süzgecinde taranacak en çok kayıt
	auditMaxTextParam = 200
)

// parseAuditTime: unix saniye, RFC3339 ya da YYYY-MM-DD (UTC). Yalnızca tarih verilen üst sınır o günü kapsar.
func parseAuditTime(v string, upper bool) (int64, error) {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n < 0 || (len(v) < 9) {
			return 0, fmt.Errorf("tarih geçersiz")
		}
		return n, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.Unix(), nil
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		if upper {
			return t.Add(24*time.Hour - time.Second).Unix(), nil
		}
		return t.Unix(), nil
	}
	return 0, fmt.Errorf("tarih geçersiz")
}

// csvSafe: elektronik tablo formülü olarak yorumlanabilecek hücreleri etkisizleştirir.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// listAudit: GET /audit
//
//	q, actor, action ("site.*" önek), status (ok|failed), ip, from, to, domain, order (asc|desc)
//	page, per_page  -> {items,total,page,per_page,pages[,facets]} (facets=1 ile süzgeç seçenekleri)
//	format=csv      -> süzgeçe uyan tüm kayıtlar (en çok 100000) CSV olarak; işlem denetim kaydına yazılır
//	parametresiz    -> son 100 kaydın dizisi (geriye dönük uyum)
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeErr(w, 400, msg) }
	text := func(k string) (string, bool) {
		v := strings.TrimSpace(q.Get(k))
		if len(v) > auditMaxTextParam {
			bad(k + " çok uzun")
			return "", false
		}
		return v, true
	}
	var f store.AuditFilter
	var ok bool
	if f.Q, ok = text("q"); !ok {
		return
	}
	if f.Actor, ok = text("actor"); !ok {
		return
	}
	if f.Action, ok = text("action"); !ok {
		return
	}
	dom, ok := text("domain")
	if !ok {
		return
	}
	dom = strings.ToLower(dom)
	f.Sub = dom
	switch st := strings.ToLower(strings.TrimSpace(q.Get("status"))); st {
	case "", "ok", "failed":
		f.Status = st
	default:
		bad("status ok veya failed olmalı")
		return
	}
	if ip := strings.TrimSpace(q.Get("ip")); ip != "" {
		p := net.ParseIP(ip)
		if p == nil {
			bad("ip geçersiz")
			return
		}
		f.IP = p.String()
	}
	var err error
	if v := strings.TrimSpace(q.Get("from")); v != "" {
		if f.From, err = parseAuditTime(v, false); err != nil {
			bad("from: " + err.Error())
			return
		}
	}
	if v := strings.TrimSpace(q.Get("to")); v != "" {
		if f.To, err = parseAuditTime(v, true); err != nil {
			bad("to: " + err.Error())
			return
		}
	}
	if f.From > 0 && f.To > 0 && f.From > f.To {
		bad("from, to tarihinden sonra olamaz")
		return
	}
	switch o := strings.ToLower(q.Get("order")); o {
	case "", "desc":
	case "asc":
		f.Asc = true
	default:
		bad("order asc veya desc olmalı")
		return
	}
	format := strings.ToLower(q.Get("format"))
	if format != "" && format != "json" && format != "csv" {
		bad("format json veya csv olmalı")
		return
	}
	page, per := 1, auditDefaultPer
	_, hasPage := q["page"]
	_, hasPer := q["per_page"]
	if hasPage {
		if page, err = strconv.Atoi(q.Get("page")); err != nil || page < 1 || page > 1000000 {
			bad("page 1 veya daha büyük bir sayı olmalı")
			return
		}
	}
	if hasPer {
		if per, err = strconv.Atoi(q.Get("per_page")); err != nil || per < 1 || per > auditMaxPer {
			bad(fmt.Sprintf("per_page 1 ile %d arasında olmalı", auditMaxPer))
			return
		}
	}
	envelope := hasPage || hasPer || q.Get("facets") == "1"

	// Alan adı süzgeci tam sözcük eşleşmesi gerektirdiğinden sunucuda bellekte uygulanır:
	// "a.com", "data.com" / "mail.a.com" kayıtlarıyla eşleşmez.
	var items []store.AuditEntry
	var total int
	switch {
	case format == "csv":
		f.Limit = auditExportMax
		if dom != "" {
			f.Limit = auditDomainScan
		}
		items, total, err = s.st.QueryAudit(f)
	case dom != "":
		f.Limit = auditDomainScan
		items, _, err = s.st.QueryAudit(f)
	default:
		if envelope {
			f.Limit, f.Offset = per, (page-1)*per
		} else {
			f.Limit = auditLegacyLimit
		}
		items, total, err = s.st.QueryAudit(f)
	}
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	if dom != "" {
		kept := items[:0]
		for _, e := range items {
			if mentionsDomain(e.Detail+" "+e.Action, dom) {
				kept = append(kept, e)
			}
		}
		items, total = kept, len(kept)
		if format != "csv" {
			if !envelope {
				if len(items) > 200 {
					items = items[:200]
				}
			} else {
				a := (page - 1) * per
				if a > len(items) {
					a = len(items)
				}
				b := a + per
				if b > len(items) {
					b = len(items)
				}
				items = items[a:b]
			}
		}
	}

	if format == "csv" {
		s.auditExport(w, r, f, dom, items, total)
		return
	}
	if !envelope {
		writeJSON(w, 200, items)
		return
	}
	pages := (total + per - 1) / per
	resp := map[string]any{"items": items, "total": total, "page": page, "per_page": per, "pages": pages}
	if q.Get("facets") == "1" {
		actors, actions, ips, ferr := s.st.AuditFacets()
		if ferr != nil {
			writeErr(w, 500, "hata")
			return
		}
		resp["facets"] = map[string]any{"actors": actors, "actions": actions, "ips": ips}
	}
	writeJSON(w, 200, resp)
}

func (s *Server) auditExport(w http.ResponseWriter, r *http.Request, f store.AuditFilter, dom string, items []store.AuditEntry, total int) {
	truncated := total > auditExportMax && len(items) >= auditExportMax
	if len(items) > auditExportMax {
		items = items[:auditExportMax]
	}
	// Dışa aktarma da bir işlemdir: kim hangi süzgeçle kaç satır aldı kaydedilir.
	s.audit(r, "audit.export", fmt.Sprintf("%d satır; %s", len(items), describeAuditFilter(f, dom)))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="denetim-kaydi-`+time.Now().UTC().Format("20060102-150405")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	if truncated {
		w.Header().Set("X-Truncated", "1")
	}
	w.WriteHeader(200)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "zaman_utc", "kullanici", "islem", "durum", "ip", "ayrinti"})
	for _, e := range items {
		st := "ok"
		if strings.HasSuffix(e.Action, ".failed") {
			st = "failed"
		}
		_ = cw.Write([]string{strconv.FormatInt(e.ID, 10), e.At.UTC().Format(time.RFC3339), csvSafe(e.Actor), csvSafe(e.Action), st, e.IP, csvSafe(e.Detail)})
	}
	cw.Flush()
}

func describeAuditFilter(f store.AuditFilter, dom string) string {
	var p []string
	add := func(k, v string) {
		if v != "" {
			p = append(p, k+"="+v)
		}
	}
	add("q", f.Q)
	add("actor", f.Actor)
	add("action", f.Action)
	add("status", f.Status)
	add("ip", f.IP)
	add("domain", dom)
	if f.From > 0 {
		add("from", time.Unix(f.From, 0).UTC().Format(time.RFC3339))
	}
	if f.To > 0 {
		add("to", time.Unix(f.To, 0).UTC().Format(time.RFC3339))
	}
	if len(p) == 0 {
		return "süzgeç yok"
	}
	return strings.Join(p, " ")
}
