package api

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Arka plan izleyici: site erişilebilirliği (dakikada bir) ve SSL sertifika süresi (6 saatte bir).
// Bulgular s.emit ile bildirim olayına dönüşür; eşleme tablosu ve sessiz saatler orada uygulanır.
const (
	watchEvery     = time.Minute
	siteDownAfter  = 2 // art arda başarısız yoklama sayısı
	sslWatchEvery  = 6 * time.Hour
	sslWarnDays    = 14
	sslCritDays    = 7
	probeTimeout   = 10 * time.Second
	probeParallel  = 8
	sslRemindEvery = 24 * time.Hour
)

type downState struct {
	fails int
	down  bool
	since time.Time
}

type watchState struct {
	mu      sync.Mutex
	sites   map[string]*downState
	sslLast time.Time
	// probe: bir sitenin yerel Caddy üzerinden yanıt verip vermediğini yoklar (testlerde değiştirilir).
	probe func(ctx context.Context, domain string) error
}

// watchInterval: yoklama aralığı. BEKTOS_WATCH_EVERY (ör. "5s"; 2 sn - 1 saat) yalnızca uçtan uca testler içindir.
func watchInterval() (every, first time.Duration) {
	every, first = watchEvery, 90*time.Second
	if v := os.Getenv("BEKTOS_WATCH_EVERY"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 2*time.Second && d <= time.Hour {
			every = d
			if first > d {
				first = d
			}
		}
	}
	return
}

// StartWatch izleyiciyi başlatır: ilk yoklama 90 sn sonra (açılışta servisler otursun), sonra dakikada bir.
func (s *Server) StartWatch() {
	every, first := watchInterval()
	go func() {
		time.Sleep(first)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			s.watchOnce(time.Now())
			<-t.C
		}
	}()
}

// probeLocal siteyi bu sunucudaki Caddy'ye (127.0.0.1:443, SNI ve Host = alan adı) yoklar. Sertifika doğrulanmaz
// (amaç erişilebilirlik; sertifika süresi ayrıca izlenir). 5xx ya da bağlantı hatası = kapalı; 2xx-4xx (yönlendirme,
// parola koruması dahil) = açık. 443 kapalıysa 80 denenir.
func probeLocal(ctx context.Context, domain string) error {
	do := func(scheme, port string) (int, error) {
		d := &net.Dialer{Timeout: 5 * time.Second}
		tr := &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return d.DialContext(ctx, network, "127.0.0.1:"+port)
			},
			TLSClientConfig:   &tls.Config{ServerName: domain, InsecureSkipVerify: true}, //nolint:gosec // yalnızca erişilebilirlik yoklaması
			DisableKeepAlives: true,
		}
		defer tr.CloseIdleConnections()
		cl := &http.Client{Transport: tr, Timeout: probeTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, "GET", scheme+"://"+domain+"/", nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "bektOS-uptime/1")
		resp, err := cl.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	code, err := do("https", "443")
	if err != nil {
		if code2, err2 := do("http", "80"); err2 == nil {
			code, err = code2, nil
		}
	}
	if err != nil {
		return fmt.Errorf("bağlanılamadı: %v", err)
	}
	if code >= 500 {
		return fmt.Errorf("HTTP %d döndü", code)
	}
	return nil
}

// watchOnce tek bir izleme turudur (testler doğrudan çağırır).
func (s *Server) watchOnce(now time.Time) {
	s.watchSites(now)
	s.watchSSL(now)
}

func (s *Server) watchSites(now time.Time) {
	list, err := s.st.ListSites()
	if err != nil {
		return
	}
	probe := s.watch.probe
	if probe == nil {
		probe = probeLocal
	}
	type res struct {
		domain string
		err    error
	}
	var targets []string
	for _, site := range list {
		if site.Status == "active" {
			targets = append(targets, site.Domain)
		}
	}
	out := make([]res, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, probeParallel)
	for i, d := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			ctx, cancel := context.WithTimeout(context.Background(), probeTimeout+6*time.Second)
			defer cancel()
			out[i] = res{d, probe(ctx, d)}
		}()
	}
	wg.Wait()

	s.watch.mu.Lock()
	if s.watch.sites == nil {
		s.watch.sites = map[string]*downState{}
	}
	live := map[string]bool{}
	var events []Event
	for _, r := range out {
		live[r.domain] = true
		st := s.watch.sites[r.domain]
		if st == nil {
			st = &downState{}
			s.watch.sites[r.domain] = st
		}
		if r.err != nil {
			st.fails++
			if st.fails >= siteDownAfter && !st.down {
				st.down, st.since = true, now
				events = append(events, Event{Kind: "site_down", Level: "crit", Site: r.domain,
					Title: "Site yanıt vermiyor: " + r.domain, Body: r.err.Error()})
			}
			continue
		}
		if st.down {
			events = append(events, Event{Kind: "site_down", Level: "info", Site: r.domain,
				Title: "Site yeniden çalışıyor: " + r.domain, Body: fmt.Sprintf("%d dakika erişilemedi.", int(now.Sub(st.since).Minutes()))})
		}
		st.fails, st.down = 0, false
	}
	for d := range s.watch.sites { // silinen ya da askıya alınan siteyi unut
		if !live[d] {
			delete(s.watch.sites, d)
		}
	}
	s.watch.mu.Unlock()
	for _, e := range events {
		s.emit(e)
	}
}

func (s *Server) watchSSL(now time.Time) {
	s.watch.mu.Lock()
	if !s.watch.sslLast.IsZero() && now.Sub(s.watch.sslLast) < sslWatchEvery {
		s.watch.mu.Unlock()
		return
	}
	s.watch.sslLast = now
	s.watch.mu.Unlock()
	certs, err := s.prov.SSL()
	if err != nil {
		return
	}
	for _, c := range certs {
		// Caddy'nin yerel CA'sı (.localhost, iç ağ adları) saatlik ömürlü, kendini yenileyen sertifika verir:
		// herkese açık güven zinciri yok ve süre dolması bir arıza değil; bildirilmez.
		if c.Status == "pending" || c.NotAfter == "" || c.DaysLeft > sslWarnDays || strings.Contains(c.Issuer, "Caddy Local Authority") {
			continue
		}
		lvl, title := "warn", fmt.Sprintf("SSL sertifikası %d gün sonra bitiyor: %s", c.DaysLeft, c.Domain)
		if c.DaysLeft == 0 {
			title = "SSL sertifikası bugün bitiyor: " + c.Domain
		}
		if c.DaysLeft < 0 {
			lvl, title = "crit", "SSL sertifikasının süresi doldu: "+c.Domain
		} else if c.DaysLeft <= sslCritDays {
			lvl = "crit"
		}
		s.emit(Event{Kind: "ssl_expiry", Level: lvl, Site: c.Domain, Title: title,
			Body:   "Caddy sertifikayı otomatik yeniler; yenilenmiyorsa alan adının A kaydını ve 80/443 kapılarını kontrol edin (Alan adları ve SSL ekranı).",
			Dedupe: "ssl:" + c.Domain + ":" + lvl, DedupeFor: sslRemindEvery})
	}
}
