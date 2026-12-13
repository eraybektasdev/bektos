package api

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// siteLinkEvery: sitelerin public/ ağaçlarındaki dışarı çıkan sembolik bağların denetim aralığı. Kısa tutulur: bağ
// bırakılıp silinene kadar geçen süre, başka sitenin dosyalarının web sunucusundan sızabileceği penceredir.
const siteLinkEvery = 5 * time.Minute

// watchSiteLinks ajana "links.sweep" yaptırır (site kullanıcısı ve web sunucusu görünümüyle tarar, site dışına,
// kullanıcının okuyamadığı bir yere giden bağları site kullanıcısıyla siler). Her silinen (ya da silinemeyen) bağ
// denetim kaydına, site başına bir bildirim olayına (site_link) yazılır; tamamlanamayan tarama da (zaman aşımı,
// readlink yok, ajan erişilemez) görünür kılınır. Bu kök çözüm değil, azaltmadır: iki tarama arasındaki pencere ve
// ayrıntılar docs/sftp.md'de.
//
// Tarama dakikalar sürebilir (çok sayıda ya da büyük ağaçlı site): izleme turunu (uptime, SSL, trafik) bloklamaması
// için ayrı bir goroutine'de çalışır ve aynı anda en çok bir tarama sürer; önceki bitmeden yenisi başlamaz.
func (s *Server) watchSiteLinks(now time.Time) {
	every := siteLinkEvery
	if os.Getenv("BEKTOS_WATCH_EVERY") != "" {
		every, _ = watchInterval()
	}
	s.watch.mu.Lock()
	if s.watch.linkBusy || (!s.watch.linkLast.IsZero() && now.Sub(s.watch.linkLast) < every) {
		s.watch.mu.Unlock()
		return
	}
	s.watch.linkLast = now
	s.watch.linkBusy = true
	s.watch.linkWG.Add(1)
	s.watch.mu.Unlock()
	go func() {
		defer s.watch.linkWG.Done()
		defer func() {
			s.watch.mu.Lock()
			s.watch.linkBusy = false
			s.watch.mu.Unlock()
		}()
		s.runLinkSweep()
	}()
}

// runLinkSweep tek taramayı yapar ve sonucu kayda/bildirime çevirir (testler watch.linkWG ile bekler).
func (s *Server) runLinkSweep() {
	rr, err := s.prov.Ext(sites.ExtOp{Op: "links.sweep"})
	if err != nil {
		s.scanProblem("", "ajan taramayı yanıtlamadı: "+err.Error())
		return
	}
	if len(rr.Data) == 0 {
		return
	}
	var ev []sites.LinkEvent
	if json.Unmarshal(rr.Data, &ev) != nil {
		return
	}
	bySite := map[string][]sites.LinkEvent{}
	var order []string
	for _, e := range ev {
		if e.Scan != "" {
			s.scanProblem(e.Domain, e.Scan)
			continue
		}
		verb := "site.link.removed"
		if !e.Removed {
			verb = "site.link.stuck"
		}
		s.st.AuditIP("system", verb, e.Domain+" "+e.Path+" -> "+e.Target, "")
		if _, ok := bySite[e.Domain]; !ok {
			order = append(order, e.Domain)
		}
		bySite[e.Domain] = append(bySite[e.Domain], e)
	}
	for _, d := range order {
		list := bySite[d]
		stuck := 0
		var shown []string
		for _, e := range list {
			if !e.Removed {
				stuck++
			}
			if len(shown) < 3 {
				shown = append(shown, strings.ReplaceAll(e.Path, "\n", " ")+" -> "+strings.ReplaceAll(e.Target, "\n", " "))
			}
		}
		body := fmt.Sprintf("%d sembolik bağ public/ içinden site dışına (kullanıcının okuyamadığı bir yere) çıkıyordu: %s", len(list), strings.Join(shown, "; "))
		if len(list) > len(shown) {
			body += fmt.Sprintf(" ve %d tane daha", len(list)-len(shown))
		}
		level := "warn"
		if stuck > 0 {
			level = "crit"
			body += fmt.Sprintf(". %d bağ SİLİNEMEDİ; elle silin.", stuck)
		} else {
			body += ". Bağlar silindi. Zamanlı görevleri ve uygulama kodunu kontrol edin: biri bu bağları oluşturuyor."
		}
		s.emit(Event{Kind: "site_link", Level: level, Site: d, Title: "Site dışına çıkan sembolik bağ silindi: " + d, Body: body,
			Dedupe: "sitelink:" + d, DedupeFor: time.Hour})
	}
}

// scanProblem: bağ taraması tamamlanamadı (domain boşsa tüm tarama). Taranamayan kısım hakkında hiçbir şey bilinmez:
// o alandaki bir bağ görünmeden kalmış olabilir. Denetim kaydı her seferinde, bildirim site başına saatte bir.
func (s *Server) scanProblem(domain, why string) {
	why = strings.Join(strings.Fields(why), " ")
	s.st.AuditIP("system", "site.link.scan_failed", domain+" "+why, "")
	title := "Sembolik bağ taraması tamamlanamadı"
	body := "Taranamayan kısımdaki bağlar görünmeden kalmış olabilir. Neden: " + why
	if domain != "" {
		title += ": " + domain
	}
	s.emit(Event{Kind: "site_link", Level: "warn", Site: domain, Title: title, Body: body,
		Dedupe: "sitelink-scan:" + domain, DedupeFor: time.Hour})
}
