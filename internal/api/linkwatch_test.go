package api

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type linkProv struct {
	sites.DryRun
	mu     sync.Mutex
	ops    []sites.ExtOp
	events []sites.LinkEvent
	fail   bool
	block  chan struct{} // when set, a sweep waits for it to be closed
}

func (p *linkProv) opCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ops)
}

func (p *linkProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	p.mu.Lock()
	p.ops = append(p.ops, op)
	block := p.block
	p.mu.Unlock()
	if block != nil {
		<-block
	}
	if p.fail {
		return sites.ExtResult{}, errString("agent reddetti")
	}
	b, _ := json.Marshal(p.events)
	return sites.ExtResult{Data: b}, nil
}

func TestWatchSiteLinks(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &linkProv{events: []sites.LinkEvent{
		{Domain: "a.example.com", Path: "public/x", Target: "/srv/sites/b.example.com/public/s", Removed: true},
		{Domain: "a.example.com", Path: "public/y", Target: "/var/lib/caddy/k", Removed: true},
		{Domain: "c.example.com", Path: "public", Target: "/srv/sites/a.example.com/public", Removed: false},
	}}
	srv := New(st, prov)
	now := time.Now()
	srv.watchSiteLinks(now)
	srv.watch.linkWG.Wait()
	rows, _ := st.ListAudit(10)
	var removed, stuck int
	for _, e := range rows {
		if e.Action == "site.link.removed" && strings.Contains(e.Detail, "a.example.com public/x -> /srv/sites/b.example.com/public/s") {
			removed++
		}
		if e.Action == "site.link.stuck" && strings.Contains(e.Detail, "c.example.com") {
			stuck++
		}
	}
	if removed != 1 || stuck != 1 {
		t.Fatalf("denetim kaydı eksik (silinen=%d, silinemeyen=%d): %+v", removed, stuck, rows)
	}
	items, _, _ := st.ListNotifications(1, 10, 0, false)
	var a, c bool
	for _, x := range items {
		if x.Kind != "site_link" {
			continue
		}
		a = a || (x.Site == "a.example.com" && x.Level == "warn" && strings.Contains(x.Body, "2 sembolik bağ"))
		c = c || (x.Site == "c.example.com" && x.Level == "crit" && strings.Contains(x.Body, "SİLİNEMEDİ"))
	}
	if !a || !c {
		t.Fatalf("site başına bildirim yok (a=%v c=%v): %+v", a, c, items)
	}
	// not again before the interval has passed; then again
	n := prov.opCount()
	srv.watchSiteLinks(now.Add(time.Minute))
	srv.watch.linkWG.Wait()
	if prov.opCount() != n {
		t.Fatal("aralık dolmadan yeniden tarandı")
	}
	srv.watchSiteLinks(now.Add(siteLinkEvery + time.Second))
	srv.watch.linkWG.Wait()
	if prov.opCount() != n+1 || prov.ops[n].Op != "links.sweep" {
		t.Fatalf("aralık dolunca taranmalı: %+v", prov.ops)
	}
	// a clean sweep says nothing
	prov.events = nil
	before, _, _ := st.ListNotifications(1, 50, 0, false)
	srv.watchSiteLinks(now.Add(5 * siteLinkEvery))
	srv.watch.linkWG.Wait()
	if after, _, _ := st.ListNotifications(1, 50, 0, false); len(after) != len(before) {
		t.Fatal("temiz taramada bildirim üretildi")
	}
}

// the sweep belongs to the regular watch round
func TestWatchOnceRunsLinkSweep(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &linkProv{}
	srv := New(st, prov)
	srv.watchOnce(time.Now())
	srv.watch.linkWG.Wait()
	for _, o := range prov.ops {
		if o.Op == "links.sweep" {
			return
		}
	}
	t.Fatalf("izleme turu bağ taramasını çağırmadı: %+v", prov.ops)
}

// Tamamlanamayan tarama (ajan hatası, zaman aşımı, readlink yok) sessiz kalmaz: denetim kaydı + bildirim.
func TestWatchSiteLinksReportsIncompleteScan(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &linkProv{events: []sites.LinkEvent{
		{Domain: "a.example.com", Scan: "web sunucusu görünümü: zaman aşımı"},
		{Scan: "tarama süresi doldu; 3 site sonraki taramaya kaldı"},
	}}
	srv := New(st, prov)
	now := time.Now()
	srv.watchSiteLinks(now)
	srv.watch.linkWG.Wait()
	rows, _ := st.ListAudit(10)
	scans := 0
	for _, e := range rows {
		if e.Action == "site.link.scan_failed" {
			scans++
		}
		if strings.HasPrefix(e.Action, "site.link.removed") {
			t.Errorf("tarama sorunu silinen bağ gibi kaydedildi: %+v", e)
		}
	}
	if scans != 2 {
		t.Fatalf("tarama sorunu denetim kaydına yazılmadı: %+v", rows)
	}
	items, _, _ := st.ListNotifications(1, 10, 0, false)
	var site, all bool
	for _, x := range items {
		if x.Kind != "site_link" {
			continue
		}
		site = site || (x.Site == "a.example.com" && x.Level == "warn" && strings.Contains(x.Body, "zaman aşımı"))
		all = all || (x.Site == "" && strings.Contains(x.Body, "3 site"))
	}
	if !site || !all {
		t.Fatalf("bildirim yok (site=%v genel=%v): %+v", site, all, items)
	}
	// the agent not answering is reported too
	prov.fail = true
	srv.watchSiteLinks(now.Add(2 * siteLinkEvery))
	srv.watch.linkWG.Wait()
	rows, _ = st.ListAudit(10)
	found := false
	for _, e := range rows {
		found = found || (e.Action == "site.link.scan_failed" && strings.Contains(e.Detail, "ajan taramayı yanıtlamadı"))
	}
	if !found {
		t.Fatalf("ajan hatası kaydedilmedi: %+v", rows)
	}
}

// Tarama izleme turunu bloklamaz ve üst üste binmez.
func TestWatchSiteLinksRunsInBackgroundOneAtATime(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &linkProv{block: make(chan struct{})}
	srv := New(st, prov)
	now := time.Now()
	done := make(chan struct{})
	go func() { srv.watchSiteLinks(now); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("izleme turu bağ taramasını bekledi (bloklandı)")
	}
	// still running: the next rounds (even after the interval) start no second sweep
	srv.watchSiteLinks(now.Add(10 * siteLinkEvery))
	srv.watchSiteLinks(now.Add(20 * siteLinkEvery))
	close(prov.block)
	srv.watch.linkWG.Wait()
	if n := prov.opCount(); n != 1 {
		t.Fatalf("sürerken %d tarama başlatıldı", n)
	}
	// after it ended, the next due round starts a new one
	srv.watchSiteLinks(now.Add(30 * siteLinkEvery))
	srv.watch.linkWG.Wait()
	if n := prov.opCount(); n != 2 {
		t.Fatalf("bitince yeni tarama başlamadı (%d)", n)
	}
}
