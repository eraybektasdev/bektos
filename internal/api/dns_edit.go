package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/cloudflare"
)

const dnsBulkMax = 100

// zoneNameOf: bölge kimliğinden bölge adını bulur (bulunamazsa ok=false). Bu çağrı aynı zamanda
// kimliğin bu hesaba ait olduğunu doğrular.
func zoneNameOf(zones []cloudflare.Zone, id string) (string, bool) {
	for _, z := range zones {
		if z.ID == id {
			return strings.ToLower(z.Name), true
		}
	}
	return "", false
}

// dnsFQDN: "@", "www" ya da tam ad biçimindeki adı bölgeye göre tam ada çevirir (küçük harf, sondaki nokta atılır).
// Noktasız biten ad bölgeye göre görecedir ("mail.eu" → "mail.eu.alan.com"); mutlak ad için sonuna nokta koyun.
func dnsFQDN(name, zone string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	abs := strings.HasSuffix(n, ".")
	n = strings.TrimSuffix(n, ".")
	switch {
	case abs && n != zone && !strings.HasSuffix(n, "."+zone):
		return n // sondaki noktalı (mutlak) ad bölge dışında: genişletilmez, çağıran reddeder
	case n == "" || n == "@":
		return zone
	case n == zone || strings.HasSuffix(n, "."+zone):
		return n
	}
	return n + "." + zone
}

// dnsSameContent: iki kayıt değeri aynı mı (TXT'de tırnaklar, ad türlerinde büyük/küçük harf ve sondaki nokta önemsiz).
func dnsSameContent(typ, a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if typ == "TXT" {
		return strings.Trim(a, `"`) == strings.Trim(b, `"`)
	}
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

func dnsRecDesc(r cloudflare.Record) string {
	d := r.Type + " " + r.Name + " " + clip(r.Content, 80)
	if r.Priority != nil {
		d += fmt.Sprintf(" (öncelik %d)", *r.Priority)
	}
	return d
}

// dnsUpdate: PUT /dns/zones/{zone}/records/{id}. Kaydın tamamı gönderilir (tür, ad, değer, TTL, proxy, öncelik);
// doğrulanır, kayıt bu bölgede yoksa 404 döner. Eski ve yeni değer denetim kaydına yazılır.
func (s *Server) dnsUpdate(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	if c == nil {
		writeErr(w, 400, "Cloudflare bağlı değil")
		return
	}
	zone, id := r.PathValue("zone"), r.PathValue("id")
	if !cloudflare.ValidID(zone) || !cloudflare.ValidID(id) {
		writeErr(w, 400, "geçersiz kimlik")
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
	zones, err := c.Zones(ctx)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	zname, ok := zoneNameOf(zones, zone)
	if !ok {
		writeErr(w, 404, "bölge bu Cloudflare hesabında yok")
		return
	}
	rec.Name = dnsFQDN(rec.Name, zname)
	existing, err := c.Records(ctx, zone)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	var old *cloudflare.Record
	for i := range existing {
		if existing[i].ID == id {
			old = &existing[i]
		}
	}
	if old == nil {
		writeErr(w, 404, "kayıt bulunamadı")
		return
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	out, err := c.Update(ctx, zone, id, rec)
	if err != nil {
		s.audit(r, "dns.update.failed", dnsRecDesc(*old))
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "dns.update", dnsRecDesc(*old)+" → "+dnsRecDesc(rec))
	writeJSON(w, 200, out)
}

type bulkItem struct {
	Index   int    `json:"index"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Status  string `json:"status"` // planned | created | exists | duplicate | invalid | failed
	Error   string `json:"error,omitempty"`
}

// dnsBulk: POST /dns/zones/{zone}/bulk {"records":[…], "dry_run":bool}. En çok 100 kayıt.
// Önce hepsi doğrulanır: biri geçersizse hiçbiri yazılmaz (400 + satır satır sonuç; dry_run'da 200 ve "invalid" sayısı). Bölgede zaten aynı kayıt
// (tür+ad+değer) varsa ya da toplu listede yineleniyorsa atlanır. dry_run=true yalnızca planı döndürür, yazmaz.
// Cloudflare'in yazma sırasında reddettiği kayıtlar "failed" olarak bildirilir; diğerleri yazılmış kalır.
func (s *Server) dnsBulk(w http.ResponseWriter, r *http.Request) {
	c := s.cf()
	if c == nil {
		writeErr(w, 400, "Cloudflare bağlı değil")
		return
	}
	zone := r.PathValue("zone")
	if !cloudflare.ValidID(zone) {
		writeErr(w, 400, "geçersiz bölge")
		return
	}
	var b struct {
		Records []cloudflare.Record `json:"records"`
		DryRun  bool                `json:"dry_run"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if len(b.Records) == 0 {
		writeErr(w, 400, "en az bir kayıt gerekli")
		return
	}
	if len(b.Records) > dnsBulkMax {
		writeErr(w, 400, fmt.Sprintf("tek seferde en çok %d kayıt eklenebilir", dnsBulkMax))
		return
	}
	ctx, cancel := dnsCtxFor(r, 90*time.Second)
	defer cancel()
	zones, err := c.Zones(ctx)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	zname, ok := zoneNameOf(zones, zone)
	if !ok {
		writeErr(w, 404, "bölge bu Cloudflare hesabında yok")
		return
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	existing, err := c.Records(ctx, zone)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	items := make([]bulkItem, len(b.Records))
	todo := make([]cloudflare.Record, len(b.Records))
	invalid := 0
	for i, rec := range b.Records {
		rec.ID = ""
		rec.Name = dnsFQDN(rec.Name, zname)
		rec.Type = strings.ToUpper(strings.TrimSpace(rec.Type))
		rec.Content = strings.TrimSpace(rec.Content)
		if rec.TTL == 0 {
			rec.TTL = 1
		}
		todo[i] = rec
		it := bulkItem{Index: i, Type: rec.Type, Name: rec.Name, Content: clip(rec.Content, 200), Status: "planned"}
		switch err := rec.Check(); {
		case err != nil:
			it.Status, it.Error = "invalid", err.Error()
			invalid++
		case rec.Name != zname && !strings.HasSuffix(rec.Name, "."+zname):
			it.Status, it.Error = "invalid", "ad bu bölgeye ait değil"
			invalid++
		default:
			for _, e := range existing {
				if e.Type == rec.Type && strings.EqualFold(e.Name, rec.Name) && dnsSameContent(rec.Type, e.Content, rec.Content) {
					it.Status = "exists"
					break
				}
			}
			for j := 0; j < i && it.Status == "planned"; j++ {
				if items[j].Status != "invalid" && todo[j].Type == rec.Type && todo[j].Name == rec.Name && dnsSameContent(rec.Type, todo[j].Content, rec.Content) {
					it.Status = "duplicate"
				}
			}
		}
		items[i] = it
	}
	count := func(st string) int {
		n := 0
		for _, it := range items {
			if it.Status == st {
				n++
			}
		}
		return n
	}
	if invalid > 0 && !b.DryRun {
		writeJSON(w, 400, map[string]any{"error": fmt.Sprintf("%d kayıt geçersiz; hiçbiri yazılmadı", invalid), "results": items})
		return
	}
	if !b.DryRun {
		for i := range items {
			if items[i].Status != "planned" {
				continue
			}
			if _, err := c.Create(ctx, zone, todo[i]); err != nil {
				items[i].Status, items[i].Error = "failed", err.Error()
				continue
			}
			items[i].Status = "created"
		}
		s.audit(r, "dns.bulk", fmt.Sprintf("%s: %d eklendi, %d atlandı, %d hata", zname, count("created"), count("exists")+count("duplicate"), count("failed")))
	}
	writeJSON(w, 200, map[string]any{
		"dry_run": b.DryRun, "zone": zname, "results": items,
		"created": count("created"), "planned": count("planned"), "invalid": invalid, "skipped": count("exists") + count("duplicate"), "failed": count("failed"),
	})
}
