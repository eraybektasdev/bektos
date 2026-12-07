package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Bayi (reseller) rolü (bkz. docs/bayiler.md). Bayi kendi müşterilerini ve sitelerini yönetir; kotası ve beyaz etiketi
// store.Reseller'dadır. Üç katman birlikte çalışır:
//  1. roleAllows (users.go) → resellerAllows: varsayılan RED; yalnızca aşağıdaki yollar ve bayinin KENDİ siteleri.
//  2. Her işleyici kendi rolünü ve sahipliği yeniden denetler (token'lar rol sistemini aşar: Role = token kapsamı).
//  3. Liste uçları scopedSiteIDs ile süzülür (müşteri ve bayi aynı yardımcıyı kullanır).

// resellerSiteKinds: bayi yalnızca bu türde site açabilir (Node/Next.js depo kurulumu yönetici işidir).
var resellerSiteKinds = map[string]bool{"wordpress": true, "static": true}

const (
	maxResellerLimit = 1_000_000 // site/müşteri sayısı üst sınırı
	maxResellerQuota = 1 << 30   // disk MB / trafik GB üst sınırı (taşma ve anlamsız değerleri engeller)
)

// ---- erişim yardımcıları (müşteri ve bayi için ortak) ----

// scopedSiteIDs müşteri ve bayi rolünün erişebildiği site kimliklerini verir; diğer roller için ok=false (kısıtsız).
func (s *Server) scopedSiteIDs(u *store.User) ([]int64, bool) {
	switch u.Role {
	case "client":
		ids, _ := s.st.UserSites(u.ID)
		return ids, true
	case "reseller":
		ids, _ := s.st.ResellerSiteIDs(u.ID)
		return ids, true
	}
	return nil, false
}

func idSet(ids []int64) map[int64]bool {
	m := make(map[int64]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// resellerAllows: bayi oturumunun erişebildiği yollar. Burada olmayan her şey (kullanıcılar, token'lar, ayarlar,
// güvenlik duvarı, DNS, e-posta, denetim kaydı, başka bayiler…) 403 alır.
func (s *Server) resellerAllows(u *store.User, r *http.Request) bool {
	p := path.Clean(r.URL.Path)
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case p == "/api/v1/sites":
		return get || r.Method == http.MethodPost // liste süzülür; oluşturma kota ve tür denetiminden geçer
	case p == "/api/v1/uptime" || p == "/api/v1/traffic/sites" || p == "/api/v1/ssl" || p == "/api/v1/wizard/options":
		return get
	case p == "/api/v1/reseller" || strings.HasPrefix(p, "/api/v1/reseller/"):
		return true // işleyiciler rolü ve müşteri sahipliğini yeniden denetler (tekil "reseller": yönetici ucu "resellers" DEĞİL)
	}
	if !strings.HasPrefix(p, "/api/v1/sites/") {
		return false
	}
	if strings.HasSuffix(p, "/clone") || strings.HasSuffix(p, "/push") || strings.HasSuffix(p, "/suspend") || strings.HasSuffix(p, "/resume") {
		return false // site çoğaltma, canlıya aktarma ve askı yönetici kararıdır
	}
	id, ok := sitePathID(p)
	if !ok {
		return false
	}
	return s.st.SiteReseller(id) == u.ID
}

// Reddedilen bayi istekleri için denetim kaydı kısıtı. Anahtar kullanıcının denetimindeki yol olduğundan ortak token ret
// haritası (tokDeny) KULLANILMAZ: bayi başına tek kova vardır, kova en çok resellerDenyBurst farklı ret tutar ve süresi
// dolunca (tokenDenyWindow) sıfırlanır. Böylece bellek sınırlıdır ve bayi kendi retlerini ya da token retlerini susturamaz:
// her pencerede ilk retler tek tek, sonrakiler için bir "çok sayıda ret" özeti yazılır.
const (
	resellerDenyBurst   = 20   // pencere başına bayi başına ayrı yazılan ret sayısı
	resellerDenyMaxKeys = 1000 // bu kadar bayi kovası birikirse süresi dolanlar budanır
	resellerDenyPathLen = 120  // denetim metni ve kova anahtarında yolun en çok uzunluğu
)

type denyBucket struct {
	start   time.Time
	seen    map[string]bool // bu pencerede yazılmış "YÖNTEM yol" (en çok resellerDenyBurst)
	flooded bool            // özet yazıldı
}

// denyAudit: reddedilen bayi isteğini (değiştiren yöntemler) denetim kaydına yazar; aynı ret 10 dakikada bir kez.
// GET/HEAD retleri yazılmaz (gezinme ve eski arayüz parçaları kayıt seli yaratmasın).
func (s *Server) denyAudit(r *http.Request, u *store.User) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return
	}
	what := clip(r.Method+" "+path.Clean(r.URL.Path), resellerDenyPathLen)
	now := time.Now()
	write, summary := false, false
	s.mu.Lock()
	if s.rsDeny == nil {
		s.rsDeny = map[string]*denyBucket{}
	}
	b := s.rsDeny[u.Username]
	if b == nil || now.Sub(b.start) >= tokenDenyWindow {
		if len(s.rsDeny) >= resellerDenyMaxKeys {
			for k, x := range s.rsDeny {
				if now.Sub(x.start) >= tokenDenyWindow {
					delete(s.rsDeny, k)
				}
			}
		}
		b = &denyBucket{start: now, seen: map[string]bool{}}
		s.rsDeny[u.Username] = b
	}
	switch {
	case b.seen[what]:
	case len(b.seen) < resellerDenyBurst:
		b.seen[what], write = true, true
	case !b.flooded:
		b.flooded, summary = true, true
	}
	s.mu.Unlock()
	if write {
		s.st.AuditIP(u.Username, "reseller.denied", what, s.clientIP(r))
	} else if summary {
		s.st.AuditIP(u.Username, "reseller.denied", clip(fmt.Sprintf("çok sayıda ret: bu 10 dakikada %d farklı ret yazıldı, sonrakiler yazılmıyor (son: %s)", resellerDenyBurst, what), 200), s.clientIP(r))
	}
}

// resellerCreateBegin: bayinin süren site kurulumunu kaydeder (bayi o sırada silinemez). Bayi kaydı yoksa false.
// Varlık denetimi ve sayaç userMu altında birlikte yapılır; silme de aynı kilit altında sayacı okur.
func (s *Server) resellerCreateBegin(rid int64) bool {
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if _, err := s.st.ResellerByID(rid); err != nil {
		return false
	}
	if s.rsMaking == nil {
		s.rsMaking = map[int64]int{}
	}
	s.rsMaking[rid]++
	return true
}

func (s *Server) resellerCreateEnd(rid int64) {
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if s.rsMaking[rid]--; s.rsMaking[rid] <= 0 {
		delete(s.rsMaking, rid)
	}
}

// resellerCreating: bayinin süren site kurulumu var mı (çağıran userMu'yu tutar).
func (s *Server) resellerCreating(rid int64) bool { return s.rsMaking[rid] > 0 }

// adminOrFullToken: yönetici oturumu ya da TAM yetkili token. Bayi verisi (e-postalar, müşteri listeleri) kullanıcı
// listesi kadar hassastır: salt okunur (read) ve özel (custom) token'lar giremez.
func (s *Server) adminOrFullToken(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(scopeKey{}) != nil {
			if userOf(r).Role != "full" {
				writeErr(w, 403, "bayi uçları yalnız yönetici oturumu ya da tam yetkili token ile kullanılabilir")
				return
			}
		} else if !s.requireAdmin(w, r) {
			return
		}
		h(w, r)
	})
}

// requireReseller: yalnızca bayi OTURUMU (token'lar rol sistemini aşar, bu yüzden açıkça reddedilir).
func (s *Server) requireReseller(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	if r.Context().Value(scopeKey{}) != nil {
		writeErr(w, 403, "bu işlem için tarayıcı oturumu gerekli (token yetmez)")
		return nil, false
	}
	u := userOf(r)
	if u.Role != "reseller" {
		writeErr(w, 403, "yalnızca bayi hesabı")
		return nil, false
	}
	return u, true
}

// ---- beyaz etiket doğrulaması (XSS güvenli: yalnızca düz metin ve https adresi; arayüz metin düğümü olarak çizer) ----

var brandNameRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._&'+()!-]*$`)

const maxBrandName, maxLogoURL = 40, 300

// cleanBrandName: boş (varsayılan "bektOS") ya da 1-40 karakterlik düz ad.
func cleanBrandName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if len([]rune(v)) > maxBrandName || !brandNameRe.MatchString(v) {
		return "", errors.New("panel adı en çok 40 karakter olmalı; yalnızca harf, rakam, boşluk ve . _ & ' + ( ) ! - kullanılabilir")
	}
	return v, nil
}

// cleanLogoURL: boş ya da https adresi. Şema, kullanıcı bilgisi, IP adresi, tırnak/açı parantezi/boşluk reddedilir.
func cleanLogoURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	bad := errors.New("logo adresi https:// ile başlayan, alan adlı (IP değil) en çok 300 karakterlik bir adres olmalı")
	if len(v) > maxLogoURL {
		return "", bad
	}
	for _, c := range v {
		if c <= 32 || c == 127 || strings.ContainsRune("\"'<>`\\", c) {
			return "", bad
		}
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" {
		return "", bad
	}
	h := strings.ToLower(u.Hostname())
	if net.ParseIP(h) != nil || !strings.Contains(h, ".") || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return "", bad
	}
	return u.String(), nil
}

// checkNewAccount: yeni hesap kullanıcı adı ve parola kuralları (createUser ile aynı).
func checkNewAccount(username, password string) string {
	if len(username) < 3 || len(username) > 64 || strings.ContainsAny(username, " \t\r\n:/") {
		return "kullanıcı adı 3-64 karakter olmalı, boşluk içermemeli"
	}
	if len(password) < 10 || len(password) > 200 {
		return "parola 10-200 karakter olmalı"
	}
	return ""
}

// ---- kullanım ve kota ----

type resellerUsage struct {
	Sites     int      `json:"sites"`
	Clients   int      `json:"clients"`
	DiskMB    int64    `json:"disk_mb"`    // site dizinleri + yerel yedekler (veritabanı ve e-posta dahil değil)
	DiskKnown bool     `json:"disk_known"` // ölçüm alınamadıysa false (disk kotası o zaman denetlenmez)
	TrafficMB int64    `json:"traffic_mb"` // bu takvim ayı (UTC), Caddy erişim günlüğünden giden bayt
	Month     string   `json:"month"`
	Full      []string `json:"full"` // dolan kotalar: sites, clients, disk, traffic
}

// usageSnapshot: site başına disk kullanımı (izleme ekranıyla ortak önbellek, en çok usageTTL eski). Ölçüm yoksa ok=false.
func (s *Server) usageSnapshot() (map[string]sites.SiteUsage, bool) {
	s.mon.mu.Lock()
	defer s.mon.mu.Unlock()
	if s.mon.usage == nil || time.Since(s.mon.usageAt) >= usageTTL {
		u, err := s.prov.Usage()
		if err != nil {
			return nil, false
		}
		if u == nil {
			u = []sites.SiteUsage{}
		}
		s.mon.usage, s.mon.usageAt = u, time.Now()
	}
	m := make(map[string]sites.SiteUsage, len(s.mon.usage))
	for _, x := range s.mon.usage {
		m[strings.ToLower(x.Domain)] = x
	}
	return m, true
}

func (s *Server) resellerUsage(rs *store.Reseller) resellerUsage {
	now := time.Now().UTC()
	out := resellerUsage{Sites: rs.Sites, Clients: rs.Clients, Month: now.Format("2006-01"), Full: []string{}}
	ids, _ := s.st.ResellerSiteIDs(rs.ID)
	set := idSet(ids)
	all, _ := s.st.ListSites()
	var domains []string
	for _, x := range all {
		if set[x.ID] {
			domains = append(domains, strings.ToLower(x.Domain))
		}
	}
	if snap, ok := s.usageSnapshot(); ok {
		out.DiskKnown = true
		var kb int64
		for _, d := range domains {
			kb += snap[d].DiskKB + snap[d].BackupKB
		}
		out.DiskMB = kb / 1024
	}
	s.collectTraffic(time.Now(), trafficReadMinAge)
	if tot, err := s.st.TrafficTotals(out.Month+"-01", now.Format("2006-01-02")); err == nil {
		var b int64
		for _, d := range domains {
			b += tot[d].Bytes
		}
		out.TrafficMB = b >> 20
	}
	l := rs.ResellerLimits
	if l.MaxSites > 0 && out.Sites >= l.MaxSites {
		out.Full = append(out.Full, "sites")
	}
	if l.MaxClients > 0 && out.Clients >= l.MaxClients {
		out.Full = append(out.Full, "clients")
	}
	if l.DiskMB > 0 && out.DiskKnown && out.DiskMB >= l.DiskMB {
		out.Full = append(out.Full, "disk")
	}
	if l.TrafficGB > 0 && out.TrafficMB >= l.TrafficGB*1024 {
		out.Full = append(out.Full, "traffic")
	}
	return out
}

// resellerSiteGate yeni site açılabilir mi: boş dize = evet, aksi halde reddetme nedeni.
func (s *Server) resellerSiteGate(rid int64) string {
	rs, err := s.st.ResellerByID(rid)
	if err != nil {
		return "bayi kaydı bulunamadı"
	}
	u := s.resellerUsage(rs)
	l := rs.ResellerLimits
	for _, f := range u.Full {
		switch f {
		case "sites":
			return fmt.Sprintf("site kotanız dolu (%d/%d); yöneticinizden artırmasını isteyin", u.Sites, l.MaxSites)
		case "disk":
			return fmt.Sprintf("disk kotanız dolu (%d/%d MB); yöneticinizden artırmasını isteyin", u.DiskMB, l.DiskMB)
		case "traffic":
			return fmt.Sprintf("bu ayki trafik kotanız dolu (%d MB / %d GB); yöneticinizden artırmasını isteyin", u.TrafficMB, l.TrafficGB)
		}
	}
	return ""
}

// ---- yönetici uçları: /resellers ----

type resellerItem struct {
	store.Reseller
	Usage resellerUsage `json:"usage"`
}

func (s *Server) resellersList(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListResellers()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	out := make([]resellerItem, len(l))
	for i := range l {
		out[i] = resellerItem{Reseller: l[i], Usage: s.resellerUsage(&l[i])}
	}
	writeJSON(w, 200, map[string]any{"resellers": out})
}

func (s *Server) resellerTarget(w http.ResponseWriter, r *http.Request) (*store.Reseller, bool) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return nil, false
	}
	rs, err := s.st.ResellerByID(id)
	if err != nil {
		writeErr(w, 404, "bayi bulunamadı")
		return nil, false
	}
	return rs, true
}

type resellerSite struct {
	ID     int64  `json:"id"`
	Domain string `json:"domain"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

// resellerDetail: bayi + kullanım + müşteriler + siteler.
func (s *Server) resellerDetail(rs *store.Reseller) map[string]any {
	clients, _ := s.st.ResellerClients(rs.ID)
	ids, _ := s.st.ResellerSiteIDs(rs.ID)
	set := idSet(ids)
	all, _ := s.st.ListSites()
	own := []resellerSite{}
	for _, x := range all {
		if set[x.ID] {
			own = append(own, resellerSite{x.ID, x.Domain, x.Kind, x.Status})
		}
	}
	return map[string]any{"reseller": rs, "usage": s.resellerUsage(rs), "clients": clients, "sites": own}
}

func (s *Server) resellerGet(w http.ResponseWriter, r *http.Request) {
	rs, ok := s.resellerTarget(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, s.resellerDetail(rs))
}

type resellerCreateReq struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	Email      string `json:"email"`
	MaxSites   *int   `json:"max_sites"`
	MaxClients *int   `json:"max_clients"`
	DiskMB     *int64 `json:"disk_mb"`
	TrafficGB  *int64 `json:"traffic_gb"`
	PanelName  string `json:"panel_name"`
	LogoURL    string `json:"logo_url"`
}

func okLimit(v, max int64) bool { return v >= 0 && v <= max }

// resellerCreate: yalnızca yönetici oturumu (parola içerir). Kota alanları ZORUNLUDUR (0 = sınırsız, açıkça yazılır).
func (s *Server) resellerCreate(w http.ResponseWriter, r *http.Request) {
	var b resellerCreateReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	b.Username = strings.TrimSpace(b.Username)
	if msg := checkNewAccount(b.Username, b.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if b.MaxSites == nil || b.MaxClients == nil || b.DiskMB == nil || b.TrafficGB == nil {
		writeErr(w, 400, "max_sites, max_clients, disk_mb ve traffic_gb zorunlu (0 = sınırsız)")
		return
	}
	lim := store.ResellerLimits{MaxSites: *b.MaxSites, MaxClients: *b.MaxClients, DiskMB: *b.DiskMB, TrafficGB: *b.TrafficGB}
	if !okLimit(int64(lim.MaxSites), maxResellerLimit) || !okLimit(int64(lim.MaxClients), maxResellerLimit) || !okLimit(lim.DiskMB, maxResellerQuota) || !okLimit(lim.TrafficGB, maxResellerQuota) {
		writeErr(w, 400, "kota değerleri 0 ile üst sınır arasında olmalı")
		return
	}
	name, err := cleanBrandName(b.PanelName)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	logo, err := cleanLogoURL(b.LogoURL)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	email, err := cleanEmail(b.Email)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if _, err := s.st.UserByName(b.Username); err == nil {
		writeErr(w, 409, "bu kullanıcı adı zaten var")
		return
	}
	if email != "" {
		if _, err := s.st.UserIDByEmail(email); err == nil {
			writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
			return
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(b.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	u, err := s.st.CreateReseller(b.Username, string(hash), email, lim, store.Brand{Name: name, LogoURL: logo})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrEmailTaken):
			writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
		case strings.Contains(err.Error(), "UNIQUE"):
			writeErr(w, 409, "bu kullanıcı adı zaten var")
		default:
			writeErr(w, 500, "bayi oluşturulamadı")
		}
		return
	}
	s.audit(r, "reseller.create", fmt.Sprintf("%s (site %d, müşteri %d, disk %d MB, trafik %d GB)", u.Username, lim.MaxSites, lim.MaxClients, lim.DiskMB, lim.TrafficGB))
	rs, err := s.st.ResellerByID(u.ID)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 201, s.resellerDetail(rs))
}

type resellerPatchReq struct {
	MaxSites   *int    `json:"max_sites"`
	MaxClients *int    `json:"max_clients"`
	DiskMB     *int64  `json:"disk_mb"`
	TrafficGB  *int64  `json:"traffic_gb"`
	PanelName  *string `json:"panel_name"`
	LogoURL    *string `json:"logo_url"`
}

// resellerPatch: kotayı ve markayı değiştirir (yönetici). Kotayı mevcut kullanımın altına çekmek var olan siteleri silmez,
// yalnızca yeni site/müşteri açılmasını engeller. Hesap parolası/e-postası için PATCH /users/{id} kullanılır.
func (s *Server) resellerPatch(w http.ResponseWriter, r *http.Request) {
	var b resellerPatchReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.MaxSites == nil && b.MaxClients == nil && b.DiskMB == nil && b.TrafficGB == nil && b.PanelName == nil && b.LogoURL == nil {
		writeErr(w, 400, "değiştirilecek alan yok (max_sites, max_clients, disk_mb, traffic_gb, panel_name, logo_url)")
		return
	}
	rs, ok := s.resellerTarget(w, r)
	if !ok {
		return
	}
	lim, brand := rs.ResellerLimits, store.Brand{Name: rs.PanelName, LogoURL: rs.LogoURL}
	var changes []string
	if b.MaxSites != nil {
		lim.MaxSites = *b.MaxSites
		if lim.MaxSites != rs.MaxSites {
			changes = append(changes, "site "+strconv.Itoa(lim.MaxSites))
		}
	}
	if b.MaxClients != nil {
		lim.MaxClients = *b.MaxClients
		if lim.MaxClients != rs.MaxClients {
			changes = append(changes, "müşteri "+strconv.Itoa(lim.MaxClients))
		}
	}
	if b.DiskMB != nil {
		lim.DiskMB = *b.DiskMB
		if lim.DiskMB != rs.DiskMB {
			changes = append(changes, "disk "+strconv.FormatInt(lim.DiskMB, 10)+" MB")
		}
	}
	if b.TrafficGB != nil {
		lim.TrafficGB = *b.TrafficGB
		if lim.TrafficGB != rs.TrafficGB {
			changes = append(changes, "trafik "+strconv.FormatInt(lim.TrafficGB, 10)+" GB")
		}
	}
	if !okLimit(int64(lim.MaxSites), maxResellerLimit) || !okLimit(int64(lim.MaxClients), maxResellerLimit) || !okLimit(lim.DiskMB, maxResellerQuota) || !okLimit(lim.TrafficGB, maxResellerQuota) {
		writeErr(w, 400, "kota değerleri 0 ile üst sınır arasında olmalı")
		return
	}
	var err error
	if b.PanelName != nil {
		if brand.Name, err = cleanBrandName(*b.PanelName); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if brand.Name != rs.PanelName { // arayüz her kayıtta markayı da gönderir: değişmeyen alan "değişti" yazılmaz
			changes = append(changes, "panel adı")
		}
	}
	if b.LogoURL != nil {
		if brand.LogoURL, err = cleanLogoURL(*b.LogoURL); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if brand.LogoURL != rs.LogoURL {
			changes = append(changes, "logo")
		}
	}
	if b.MaxSites != nil || b.MaxClients != nil || b.DiskMB != nil || b.TrafficGB != nil {
		if err := s.st.SetResellerLimits(rs.ID, lim); err != nil {
			writeErr(w, 500, "kaydedilemedi")
			return
		}
	}
	if b.PanelName != nil || b.LogoURL != nil {
		if err := s.st.SetResellerBrand(rs.ID, brand); err != nil {
			writeErr(w, 500, "kaydedilemedi")
			return
		}
	}
	if len(changes) > 0 { // yalnız gerçekten değişen alanlar yazılır; hiçbiri değişmediyse kayıt yok
		s.audit(r, "reseller.update", rs.Username+": "+strings.Join(changes, ", "))
	}
	nr, err := s.st.ResellerByID(rs.ID)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, s.resellerDetail(nr))
}

// resellerDelete: yalnızca yönetici oturumu. Müşterisi ya da sitesi olan bayi silinemez (veri sahipsiz kalmasın).
func (s *Server) resellerDelete(w http.ResponseWriter, r *http.Request) {
	rs, ok := s.resellerTarget(w, r)
	if !ok {
		return
	}
	s.userMu.Lock()
	defer s.userMu.Unlock()
	rs, err := s.st.ResellerByID(rs.ID) // kilit altında yeniden oku
	if err != nil {
		writeErr(w, 404, "bayi bulunamadı")
		return
	}
	if rs.Clients > 0 || rs.Sites > 0 {
		s.audit(r, "reseller.delete.failed", fmt.Sprintf("%s: %d müşteri, %d site var", rs.Username, rs.Clients, rs.Sites))
		writeErr(w, 409, fmt.Sprintf("bayinin %d müşterisi ve %d sitesi var; önce onları silin", rs.Clients, rs.Sites))
		return
	}
	if s.resellerCreating(rs.ID) {
		s.audit(r, "reseller.delete.failed", rs.Username+": süren site kurulumu var")
		writeErr(w, 409, "bayinin şu an süren bir site kurulumu var; bitince yeniden deneyin")
		return
	}
	if err := s.st.DeleteUser(rs.ID); err != nil {
		writeErr(w, 500, "silinemedi")
		return
	}
	s.audit(r, "reseller.delete", rs.Username)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- bayinin kendi uçları: /reseller ----

func (s *Server) resellerSelf(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	rs, err := s.st.ResellerByID(u.ID)
	if err != nil {
		writeErr(w, 404, "bayi kaydı bulunamadı")
		return
	}
	writeJSON(w, 200, map[string]any{"reseller": rs, "usage": s.resellerUsage(rs)})
}

// resellerBrandSet: bayi yalnızca KENDİ markasını değiştirir (kota alanları gövdede kabul edilmez: bilinmeyen alan 400).
func (s *Server) resellerBrandSet(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	var b struct {
		PanelName *string `json:"panel_name"`
		LogoURL   *string `json:"logo_url"`
	}
	if err := decode(r, &b); err != nil || (b.PanelName == nil && b.LogoURL == nil) {
		writeErr(w, 400, "geçersiz istek (panel_name, logo_url)")
		return
	}
	rs, err := s.st.ResellerByID(u.ID)
	if err != nil {
		writeErr(w, 404, "bayi kaydı bulunamadı")
		return
	}
	brand := store.Brand{Name: rs.PanelName, LogoURL: rs.LogoURL}
	if b.PanelName != nil {
		if brand.Name, err = cleanBrandName(*b.PanelName); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if b.LogoURL != nil {
		if brand.LogoURL, err = cleanLogoURL(*b.LogoURL); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if err := s.st.SetResellerBrand(u.ID, brand); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.audit(r, "reseller.brand", clip(brand.Name+" "+brand.LogoURL, 200))
	writeJSON(w, 200, map[string]any{"ok": true, "brand": brand})
}

func (s *Server) resellerCustomers(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	l, err := s.st.ResellerClients(u.ID)
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	writeJSON(w, 200, l)
}

// myCustomer: yol kimliğindeki müşteri bu bayinin değilse 404 (var olmayanla aynı yanıt: başka bayinin müşterisi sızmaz).
func (s *Server) myCustomer(w http.ResponseWriter, r *http.Request, rid int64) (*store.User, bool) {
	id, err := strconv.ParseInt(r.PathValue("uid"), 10, 64)
	if err != nil || !s.st.IsResellerClient(rid, id) {
		writeErr(w, 404, "müşteri bulunamadı")
		return nil, false
	}
	u, err := s.st.UserByID(id)
	if err != nil {
		writeErr(w, 404, "müşteri bulunamadı")
		return nil, false
	}
	return u, true
}

// resellerCustomerCreate: bayinin müşterisi (rol HER ZAMAN client; gövdede rol alanı kabul edilmez).
func (s *Server) resellerCustomerCreate(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	var b struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	b.Username = strings.TrimSpace(b.Username)
	if msg := checkNewAccount(b.Username, b.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	email, err := cleanEmail(b.Email)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if _, err := s.st.UserByName(b.Username); err == nil {
		writeErr(w, 409, "bu kullanıcı adı zaten var")
		return
	}
	if email != "" {
		if _, err := s.st.UserIDByEmail(email); err == nil {
			writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
			return
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(b.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	c, err := s.st.CreateClientFor(me.ID, b.Username, string(hash), email)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrQuota):
			s.audit(r, "reseller.customer.create.failed", b.Username+": müşteri kotası dolu")
			writeErr(w, 403, "müşteri kotanız dolu; yöneticinizden artırmasını isteyin")
		case errors.Is(err, store.ErrEmailTaken):
			writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
		case strings.Contains(err.Error(), "UNIQUE"):
			writeErr(w, 409, "bu kullanıcı adı zaten var")
		default:
			writeErr(w, 500, "müşteri oluşturulamadı")
		}
		return
	}
	s.audit(r, "reseller.customer.create", c.Username)
	c.Sites = []int64{}
	writeJSON(w, 201, c)
}

// resellerCustomerPatch: müşterinin e-postası ve parolası (parola sıfırlanınca müşterinin oturumları kapanır).
func (s *Server) resellerCustomerPatch(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	var b struct {
		Email    *string `json:"email"`
		Password *string `json:"password"`
	}
	if err := decode(r, &b); err != nil || (b.Email == nil && b.Password == nil) {
		writeErr(w, 400, "geçersiz istek (email, password)")
		return
	}
	var email string
	if b.Email != nil {
		var err error
		if email, err = cleanEmail(*b.Email); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if b.Password != nil && (len(*b.Password) < 10 || len(*b.Password) > 200) {
		writeErr(w, 400, "parola 10-200 karakter olmalı")
		return
	}
	s.userMu.Lock()
	defer s.userMu.Unlock()
	c, ok := s.myCustomer(w, r, me.ID)
	if !ok {
		return
	}
	var hash []byte
	if b.Password != nil {
		var err error
		if hash, err = bcrypt.GenerateFromPassword([]byte(*b.Password), bcrypt.DefaultCost); err != nil {
			writeErr(w, 500, "hata")
			return
		}
	}
	var changes []string
	if b.Email != nil && email != c.Email {
		if email != "" {
			if other, err := s.st.UserIDByEmail(email); err == nil && other != c.ID {
				writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
				return
			}
		}
		if err := s.st.SetUserEmail(c.ID, email); err != nil {
			if errors.Is(err, store.ErrEmailTaken) {
				writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
				return
			}
			writeErr(w, 500, "kaydedilemedi")
			return
		}
		changes = append(changes, "e-posta")
	}
	if b.Password != nil {
		if err := s.st.SetPassword(c.ID, string(hash)); err != nil {
			writeErr(w, 500, "kaydedilemedi")
			return
		}
		_ = s.st.DeleteUserSessions(c.ID)
		changes = append(changes, "parola sıfırlandı, oturumlar kapatıldı")
	}
	if len(changes) > 0 {
		s.audit(r, "reseller.customer.update", c.Username+": "+strings.Join(changes, ", "))
	}
	nu, err := s.st.UserByID(c.ID)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	nu.PasswordHash = ""
	nu.Sites, _ = s.st.UserSites(nu.ID)
	writeJSON(w, 200, nu)
}

// resellerCustomerSites: müşterinin erişeceği siteler (yalnızca bayinin kendi siteleri; aksi halde hiçbiri uygulanmaz).
func (s *Server) resellerCustomerSites(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	var b struct {
		Sites []int64 `json:"sites"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	c, ok := s.myCustomer(w, r, me.ID)
	if !ok {
		return
	}
	var pkg *store.Package
	if pid := s.st.UserPackageID(c.ID); pid != 0 {
		pkg, _ = s.st.PackageByID(pid)
	}
	if pkg != nil && pkg.MaxSites > 0 && len(b.Sites) > pkg.MaxSites {
		writeErr(w, 400, fmt.Sprintf("“%s” paketi en fazla %d siteye izin veriyor", pkg.Name, pkg.MaxSites))
		return
	}
	if err := s.st.SetClientSitesOf(me.ID, c.ID, b.Sites); err != nil {
		if errors.Is(err, store.ErrForeignSite) {
			s.audit(r, "reseller.customer.sites.failed", c.Username+": bayiye ait olmayan site")
			writeErr(w, 400, "listedeki bazı siteler size ait değil ya da yok")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "müşteri bulunamadı")
			return
		}
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.audit(r, "reseller.customer.sites", c.Username)
	s.applyPackage(c.ID, pkg)
	c.PasswordHash = ""
	c.Sites, _ = s.st.UserSites(c.ID)
	writeJSON(w, 200, c)
}

// resellerCustomerDelete: müşteri hesabını siler (oturumları ve site atamaları gider; siteler bayide kalır).
func (s *Server) resellerCustomerDelete(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireReseller(w, r)
	if !ok {
		return
	}
	s.userMu.Lock()
	defer s.userMu.Unlock()
	c, ok := s.myCustomer(w, r, me.ID)
	if !ok {
		return
	}
	if err := s.st.DeleteUser(c.ID); err != nil {
		writeErr(w, 500, "silinemedi")
		return
	}
	s.audit(r, "reseller.customer.delete", c.Username)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
