package agent

import (
	"sort"
	"strings"
	"sync"
)

// Kilit düzeni (ajan): üç katman.
//
//  1. Site kilidi (siteLocks): alan adı başına bir muteks. Bir sitenin dosyalarına/veritabanına dokunan her işlem
//     önce o sitenin kilidini alır. Kiracı kodunu çalıştıran uzun işlemler (wp-cli: wp-config.php ve mu-plugins'i site
//     sahibi yazabilir) YALNIZ bu kilidi tutar (lockSiteWP): takılan bir wp-cli yalnız kendi sitesini bekletir.
//  2. Genel kilit (Linux.mu): paylaşılan kaynaklar (Caddy yeniden yüklemesi, nftables, apt, docker, MariaDB sunucu
//     ayarı, PHP-FPM havuz dizini...). Site yapılandırmasını değiştiren işlemler (lockSite) bunu da alır, ama HER ZAMAN
//     site kilidinden SONRA.
//  3. Servis kilidi (Linux.svc, RWMutex): MariaDB/PHP-FPM gibi paylaşılan servisleri yeniden başlatan işlemler
//     (sistem güncellemesi uygulama, MariaDB uzak erişim anahtarı) yazar olarak, genel kilitten ÖNCE alır; yalnız site
//     kilidi tutan wp-cli işlemleri (lockSiteWP) okur olarak, site kilidinden sonra alır. Böylece genel kilit
//     daraltılsa da "servis yeniden başlarken yarım kalan güncelleme/yedek" durumu eskisi gibi dışlanır.
//
// Sıra her yerde aynıdır: [servis yazar] -> site kilidi (birden çoksa alan adına göre sıralı) -> [servis okur | genel
// kilit]. lockSiteWP genel kilidi ALMAZ ve genel kilit tutan kod hiçbir zaman site kilidi beklemez (genel kilit
// tutarken lockSite/lockSiteWP çağrılmaz); bu yüzden döngü oluşamaz.
// Kilitler panik güvenlidir: hepsi `defer l.lockSite(d)()` biçiminde alınır (kaynak tarayan test: lock_guard_test.go).

type siteLockEnt struct {
	mu   sync.Mutex
	refs int // bekleyen + tutan sayısı; 0 olunca kayıt silinir (geçersiz alan adlarıyla harita şişmez)
}

type siteLocks struct {
	mu sync.Mutex
	m  map[string]*siteLockEnt
}

// lock alan adının kilidini alır ve açan işlevi döndürür (birden çok kez çağrılırsa yalnız ilki açar).
func (s *siteLocks) lock(domain string) func() {
	domain = siteLockKey(domain)
	s.mu.Lock()
	if s.m == nil {
		s.m = map[string]*siteLockEnt{}
	}
	e := s.m[domain]
	if e == nil {
		e = &siteLockEnt{}
		s.m[domain] = e
	}
	e.refs++
	s.mu.Unlock()
	e.mu.Lock()
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Unlock()
			s.mu.Lock()
			if e.refs--; e.refs == 0 {
				delete(s.m, domain)
			}
			s.mu.Unlock()
		})
	}
}

// siteLockKey: kilit anahtarı küçük harfli, sondaki noktasız alan adıdır (çağıranlar doğrulanmış ya da ham alan adı
// verebilir; "A.com" ve "a.com" aynı kilidi paylaşmalı).
func siteLockKey(domain string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
}

// held, kayıtlı (tutulan ya da bekleyen) site kilidi sayısı (testler).
func (s *siteLocks) held() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// lockSiteWP: kiracı kodu çalıştıran (wp-cli) ve paylaşılan kaynağa (Caddy, nftables, apt, docker) dokunmayan işlemler
// için: site kilidi + servis kilidinin okuma tarafı; genel kilit ALINMAZ. Dönen işlev ikisini ters sırayla açar.
func (l *Linux) lockSiteWP(domain string) func() {
	unlockSite := l.sl.lock(domain)
	l.svc.RLock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.svc.RUnlock()
			unlockSite()
		})
	}
}

// lockServices: paylaşılan servisleri yeniden başlatan işlemler (yazar). Genel kilitten ÖNCE alınır; wp-cli işlemleri
// bitene kadar bekler, bekleyen yazar yeni wp-cli işlemlerini de tutar (aç kalma yok).
func (l *Linux) lockServices() func() {
	l.svc.Lock()
	var once sync.Once
	return func() { once.Do(l.svc.Unlock) }
}

// lockSite site kilidini, sonra genel kilidi alır (site yapılandırmasını değiştiren işlemler). Dönen işlev ikisini
// ters sırayla açar; panikte de çalışsın diye `defer l.lockSite(d)()` biçiminde kullanın.
func (l *Linux) lockSite(domain string) func() {
	unlockSite := l.sl.lock(domain)
	l.mu.Lock()
	var once sync.Once // a second call must not unlock the (then foreign) global lock: that is a fatal runtime error
	return func() {
		once.Do(func() {
			l.mu.Unlock()
			unlockSite()
		})
	}
}

// lockSites birden çok sitenin kilidini alan adına göre sıralı alır (Clone/Push/Move: iki yön aynı anda çalışsa da
// kilit sırası aynı olduğu için kilitlenme olmaz), sonra genel kilidi.
func (l *Linux) lockSites(domains ...string) func() {
	ds := make([]string, 0, len(domains))
	for _, d := range domains {
		if k := siteLockKey(d); k != "" { // boş ad (yok sayılan ikinci site) kilit almaz; "A.com" ve "a.com" aynı anahtar
			ds = append(ds, k)
		}
	}
	sort.Strings(ds)
	var unlocks []func()
	prev := ""
	for i, d := range ds {
		if i > 0 && d == prev {
			continue
		}
		prev = d
		unlocks = append(unlocks, l.sl.lock(d))
	}
	l.mu.Lock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Unlock()
			for i := len(unlocks) - 1; i >= 0; i-- {
				unlocks[i]()
			}
		})
	}
}

// globalHold, genel kilidi bir işlemin ortasında bırakmaya (ve gerekirse yeniden almaya) izin verir: sağlık beklemesi,
// arşiv açma gibi uzun, paylaşılan kaynağa dokunmayan adımlardan önce bırakılır. Tek gorutinde kullanılır. release birden
// çok kez çağrılabilir; panikte de çalışsın diye alınır alınmaz `defer g.release()` yazılır (ertelenmiş çağrı kilit o an
// bizdeyse bırakır, değilse hiçbir şey yapmaz).
type globalHold struct {
	l    *Linux
	held bool
}

// holdGlobal genel kilidi alır (çağıran site kilidini zaten tutuyor olmalı).
func (l *Linux) holdGlobal() *globalHold {
	l.mu.Lock()
	return &globalHold{l: l, held: true}
}

func (g *globalHold) release() {
	if g.held {
		g.held = false
		g.l.mu.Unlock()
	}
}

// set kilidi alır (on) ya da bırakır (!on); zaten o durumdaysa hiçbir şey yapmaz.
func (g *globalHold) set(on bool) {
	if !on {
		g.release()
		return
	}
	if !g.held {
		g.l.mu.Lock()
		g.held = true
	}
}
