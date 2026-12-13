package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// WordPress Toolkit genişletmeleri (bkz. docs/wp-toolkit.md): güncelleme politikası, wordpress.org'da eklenti/tema
// arama ve kurma, WordPress kullanıcı yönetimi, serialize güvenli arama-değiştirme. Serbest komut yoktur: her işlem
// tiplenmiştir, ajan her alanı yeniden doğrular. Parola yanıtı yalnız bir kez gösterilir, denetim kaydına yazılmaz.

func wpKitLimits() map[string]int {
	return map[string]int{"query": sites.MaxWPQuery, "pairs": sites.MaxWPPairs, "replace_len": sites.MaxWPReplace,
		"search_min": sites.MinWPSearch, "users": sites.MaxWPUsers, "per_page": sites.WPSearchPerPage}
}

func (s *Server) wpKitWritable(w http.ResponseWriter, site *store.Site) bool {
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return false
	}
	return true
}

// wpKitRun calls the agent; on failure it answers 400 with the agent's steps (a rollback report, for instance).
func (s *Server) wpKitRun(w http.ResponseWriter, r *http.Request, site *store.Site, op sites.WPKitOp, audit, detail string) (sites.WPKitResult, bool) {
	if err := sites.ValidateWPKitOp(op, site.Domain); err != nil {
		writeErr(w, 400, err.Error())
		return sites.WPKitResult{}, false
	}
	res, err := s.prov.WPKit(site.Domain, op)
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", site.Domain+" "+detail)
		}
		writeJSON(w, 400, map[string]any{"error": err.Error(), "steps": res.Steps})
		return res, false
	}
	if audit != "" {
		s.audit(r, audit, site.Domain+" "+detail) // never the generated password or the replaced texts in full
	}
	return res, true
}

// wpSearchGet: GET /sites/{id}/wp/search?type=plugin|theme&q=&page=  (wordpress.org; salt okunur)
func (s *Server) wpSearchGet(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	op := sites.WPKitOp{Op: "search", Kind: q.Get("type"), Query: strings.TrimSpace(q.Get("q")), Page: page}
	res, ok := s.wpKitRun(w, r, site, op, "", "")
	if !ok {
		return
	}
	if res.Items == nil {
		res.Items = []sites.WPFound{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"items": res.Items, "has_more": res.HasMore, "page": page, "limits": wpKitLimits()})
}

// wpInstallPost: POST /sites/{id}/wp/install {type, slug, version, activate}. Yalnız wordpress.org adıyla kurulur.
func (s *Server) wpInstallPost(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Type     string `json:"type"`
		Slug     string `json:"slug"`
		Version  string `json:"version"`
		Activate bool   `json:"activate"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	op := sites.WPKitOp{Op: "install", Kind: b.Type, Slug: strings.TrimSpace(b.Slug), Version: strings.TrimSpace(b.Version), Activate: b.Activate}
	if err := sites.ValidateWPKitOp(op, site.Domain); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.wpKitWritable(w, site) {
		return
	}
	act := "kur"
	if b.Activate {
		act = "kur+etkinleştir"
	}
	res, ok := s.wpKitRun(w, r, site, op, "wp.install", b.Type+" "+op.Slug+" "+act)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

// wpUsersGet: GET /sites/{id}/wp/users
func (s *Server) wpUsersGet(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	res, ok := s.wpKitRun(w, r, site, sites.WPKitOp{Op: "users"}, "", "")
	if !ok {
		return
	}
	if res.Users == nil {
		res.Users = []sites.WPUser{}
	}
	if res.Roles == nil {
		res.Roles = []string{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"users": res.Users, "total": res.Total, "roles": res.Roles, "limits": wpKitLimits()})
}

func wpUserID(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("uid"))
	if err != nil || n < 1 {
		writeErr(w, 400, "geçersiz kullanıcı")
		return 0, false
	}
	return n, true
}

// wpUserPasswordPost: POST /sites/{id}/wp/users/{uid}/password {confirm_domain}. Yeni rastgele parola yalnız bu yanıtta döner.
func (s *Server) wpUserPasswordPost(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	uid, ok := wpUserID(w, r)
	if !ok {
		return
	}
	var b struct {
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if !s.wpKitWritable(w, site) {
		return
	}
	if !needConfirm(w, site, b.ConfirmDomain, "parolayı sıfırlamak kullanıcının eski parolasını geçersiz kılar ve açık oturumlarını kapatır") {
		return
	}
	res, ok := s.wpKitRun(w, r, site, sites.WPKitOp{Op: "user_password", UserID: uid}, "wp.user.password", "kullanıcı #"+strconv.Itoa(uid))
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"login": res.Login, "password": res.Password, "steps": res.Steps})
}

// wpUserRolePost: POST /sites/{id}/wp/users/{uid}/role {role, confirm_domain}. Yönetici rolünü vermek ya da almak onay ister.
func (s *Server) wpUserRolePost(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	uid, ok := wpUserID(w, r)
	if !ok {
		return
	}
	var b struct {
		Role          string `json:"role"`
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	op := sites.WPKitOp{Op: "user_role", UserID: uid, Role: strings.TrimSpace(b.Role)}
	if err := sites.ValidateWPKitOp(op, site.Domain); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.wpKitWritable(w, site) {
		return
	}
	cur, err := s.prov.WPKit(site.Domain, sites.WPKitOp{Op: "users"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var target *sites.WPUser
	for i := range cur.Users {
		if cur.Users[i].ID == uid {
			target = &cur.Users[i]
		}
	}
	if target == nil {
		writeErr(w, 404, "kullanıcı bulunamadı")
		return
	}
	admin := op.Role == "administrator"
	for _, x := range target.Roles {
		admin = admin || x == "administrator"
	}
	if admin && !needConfirm(w, site, b.ConfirmDomain, "yönetici rolü verilirken ya da alınırken sitenin tüm denetimi el değiştirir") {
		return
	}
	res, ok := s.wpKitRun(w, r, site, op, "wp.user.role", target.Login+" → "+op.Role)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

// wpReplacePost: POST /sites/{id}/wp/searchreplace {pairs:[{search,replace}] | search, replace, dry_run, precise, confirm_domain}.
// Önizleme (dry_run) yalnız okur; uygulama önce yedek alır, site bozulursa geri yükler ve alan adı onayı ister.
func (s *Server) wpReplacePost(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Pairs         []sites.WPReplacePair `json:"pairs"`
		Search        string                `json:"search"`
		Replace       string                `json:"replace"`
		DryRun        bool                  `json:"dry_run"`
		Precise       *bool                 `json:"precise"`
		ConfirmDomain string                `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if len(b.Pairs) == 0 && b.Search != "" {
		b.Pairs = []sites.WPReplacePair{{Search: b.Search, Replace: b.Replace}}
	}
	op := sites.WPKitOp{Op: "replace", Pairs: b.Pairs, DryRun: b.DryRun, Precise: b.Precise == nil || *b.Precise}
	if err := sites.ValidateWPKitOp(op, site.Domain); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	detail := fmt.Sprintf("%d çift, ilk: %s", len(op.Pairs), clip(op.Pairs[0].Search, 60))
	if b.DryRun {
		res, ok := s.wpKitRun(w, r, site, op, "", "")
		if !ok {
			return
		}
		writeJSON(w, 200, map[string]any{"replace": res.Replace, "steps": res.Steps})
		return
	}
	if r.Context().Value(scopeKey{}) != nil {
		writeErr(w, 403, "uygulamak için tarayıcı oturumu gerekli (token yalnız önizleme yapabilir: dry_run:true)")
		return
	}
	if !s.wpKitWritable(w, site) {
		return
	}
	if !needConfirm(w, site, b.ConfirmDomain, "arama-değiştirme veritabanını kalıcı olarak değiştirir (önce otomatik yedek alınır; önizlemeyi görmeden uygulamayın)") {
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, ok := s.wpKitRun(w, r, site, op, "wp.searchreplace", detail)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"replace": res.Replace, "steps": res.Steps})
}

// ---- güncelleme politikası ----

type wpPolicyView struct {
	store.WPPolicy
	Configured bool       `json:"configured"` // false: site hiçbir şeyi otomatik güncellemiyor
	NextRun    *time.Time `json:"next_run,omitempty"`
}

func wpPolicyViewOf(p store.WPPolicy, configured bool) wpPolicyView {
	v := wpPolicyView{WPPolicy: p, Configured: configured}
	if p.Enabled {
		n := p.NextSlot(time.Now())
		v.NextRun = &n
	}
	return v
}

func (s *Server) wpPolicyFor(site *store.Site) (wpPolicyView, error) {
	p, err := s.st.WPPolicyOf(site.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return wpPolicyViewOf(store.DefaultWPPolicy(site.ID), false), nil
	case err != nil:
		return wpPolicyView{}, err
	}
	return wpPolicyViewOf(p, true), nil
}

type wpPolicyReq struct {
	Enabled bool   `json:"enabled"`
	Core    string `json:"core"`
	Plugins bool   `json:"plugins"`
	Themes  bool   `json:"themes"`
	Freq    string `json:"freq"`
	Hour    int    `json:"hour"`
	Weekday int    `json:"weekday"`
}

func (b wpPolicyReq) policy(siteID int64) store.WPPolicy {
	p := store.WPPolicy{SiteID: siteID, Enabled: b.Enabled, Core: b.Core, Plugins: b.Plugins, Themes: b.Themes, Freq: b.Freq, Hour: b.Hour, Weekday: b.Weekday}
	if p.Core == "" {
		p.Core = store.WPCoreMinor
	}
	if p.Freq == "" {
		p.Freq = store.SchedDaily
	}
	return p
}

func policyText(p store.WPPolicy) string {
	if !p.Enabled {
		return "kapalı"
	}
	f := fmt.Sprintf("çekirdek=%s eklenti=%t tema=%t %s %02d:00", p.Core, p.Plugins, p.Themes, p.Freq, p.Hour)
	if p.Freq == store.SchedWeekly {
		f += fmt.Sprintf(" g%d", p.Weekday)
	}
	return f
}

// wpPolicyGet: GET /sites/{id}/wp/update-policy
func (s *Server) wpPolicyGet(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	v, err := s.wpPolicyFor(site)
	if err != nil {
		writeErr(w, 500, "politika okunamadı")
		return
	}
	writeJSON(w, 200, v)
}

// wpPolicyPut: PUT /sites/{id}/wp/update-policy. Her yeni sürümü (büyük sürüm dahil) otomatik uygulamak alan adı onayı ister.
func (s *Server) wpPolicyPut(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		wpPolicyReq
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	p := b.policy(site.ID)
	if err := p.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if p.Enabled && p.Core == store.WPCoreAll && !needConfirm(w, site, b.ConfirmDomain, "çekirdeğin büyük sürümlerini de otomatik güncellemek eklenti/tema uyumsuzluğuyla siteyi bozabilir (bozulursa yedekten geri yüklenir)") {
		return
	}
	if err := s.st.SetWPPolicy(p, time.Now()); err != nil {
		writeErr(w, 500, "politika kaydedilemedi")
		return
	}
	s.audit(r, "wp.policy", site.Domain+" "+policyText(p))
	v, err := s.wpPolicyFor(site)
	if err != nil {
		writeErr(w, 500, "politika okunamadı")
		return
	}
	writeJSON(w, 200, v)
}

// runWPPolicy applies the stored policy of one site now. actor is the audit name (user or "zamanlayıcı").
func (s *Server) runWPPolicy(site store.Site, p store.WPPolicy, actor, ip string, now time.Time) (sites.WPKitResult, error) {
	op := sites.WPKitOp{Op: "policy_run", Core: p.Core, Plugins: p.Plugins, Themes: p.Themes}
	res, err := func() (sites.WPKitResult, error) {
		s.createMu.Lock()
		defer s.createMu.Unlock() // released even if the provisioner panics
		return s.prov.WPKit(site.Domain, op)
	}()
	status, msg := "ok", strings.Join(res.Steps, " · ")
	switch {
	case err != nil:
		status, msg = "failed", err.Error()
		s.st.AuditIP(actor, "wp.policy.run.failed", site.Domain+" "+clip(err.Error(), 200), ip)
		s.emit(Event{Kind: "wp_update", Level: "crit", Site: site.Domain, Title: "WordPress güncellemesi başarısız: " + site.Domain, Body: err.Error()})
	case res.Nothing:
		status = "nothing"
		s.st.AuditIP(actor, "wp.policy.run", site.Domain+" güncelleme yok", ip)
	default:
		s.st.AuditIP(actor, "wp.policy.run", site.Domain+" güncellendi", ip)
	}
	if merr := s.st.MarkWPPolicyRun(site.ID, now, status, msg); merr != nil {
		log.Printf("wp güncelleme politikası: sonuç yazılamadı: %v", merr)
	}
	return res, err
}

// wpPolicyRun: POST /sites/{id}/wp/update-policy/run: kayıtlı politikayı şimdi uygular (yedek, güncelleme, sağlık denetimi, geri yükleme).
func (s *Server) wpPolicyRun(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	p, err := s.st.WPPolicyOf(site.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 400, "bu site için henüz bir güncelleme politikası kaydedilmedi")
		return
	} else if err != nil {
		writeErr(w, 500, "politika okunamadı")
		return
	}
	if err := p.Validate(); err != nil || (p.Core == store.WPCoreOff && !p.Plugins && !p.Themes) {
		writeErr(w, 400, "politika hiçbir şeyi güncellemiyor; önce çekirdek, eklenti ya da tema seçin")
		return
	}
	if !s.wpKitWritable(w, site) {
		return
	}
	res, err := s.runWPPolicy(*site, p, userOf(r).Username, s.clientIP(r), time.Now())
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "güncelleme başarısız: " + err.Error(), "steps": res.Steps})
		return
	}
	writeJSON(w, 200, map[string]any{"nothing": res.Nothing, "steps": res.Steps})
}

// ---- toplu ----

type wpPolicyRow struct {
	Site   store.Site   `json:"site"`
	Policy wpPolicyView `json:"policy"`
}

// wpPolicyList: GET /wp/update-policy: tüm WordPress siteleri ve politikaları (yönetici ve izleyici).
func (s *Server) wpPolicyList(w http.ResponseWriter, r *http.Request) {
	all, err := s.st.ListSites()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	pols, err := s.st.ListWPPolicies()
	if err != nil {
		writeErr(w, 500, "politikalar okunamadı")
		return
	}
	by := map[int64]store.WPPolicy{}
	for _, p := range pols {
		by[p.SiteID] = p
	}
	rows := []wpPolicyRow{}
	for _, st := range all {
		if st.Kind != "wordpress" {
			continue
		}
		if p, ok := by[st.ID]; ok {
			rows = append(rows, wpPolicyRow{Site: st, Policy: wpPolicyViewOf(p, true)})
		} else {
			rows = append(rows, wpPolicyRow{Site: st, Policy: wpPolicyViewOf(store.DefaultWPPolicy(st.ID), false)})
		}
	}
	writeJSON(w, 200, map[string]any{"sites": rows})
}

// wpPolicyBulk: PUT /wp/update-policy {site_ids | all, policy…, confirm}: aynı politikayı birçok WordPress sitesine uygular.
// Yalnız yönetici. Her yeni sürümü (core=all) toplu açmak confirm:"major" ister.
func (s *Server) wpPolicyBulk(w http.ResponseWriter, r *http.Request) {
	var b struct {
		wpPolicyReq
		SiteIDs []int64 `json:"site_ids"`
		All     bool    `json:"all"`
		Confirm string  `json:"confirm"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if !b.All && len(b.SiteIDs) == 0 {
		writeErr(w, 400, "site_ids verin ya da all:true gönderin")
		return
	}
	if len(b.SiteIDs) > 500 {
		writeErr(w, 400, "en fazla 500 site")
		return
	}
	p := b.policy(0)
	if err := p.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if p.Enabled && p.Core == store.WPCoreAll && b.Confirm != "major" {
		writeErr(w, 400, "çekirdeğin büyük sürümlerini toplu olarak otomatik güncellemek siteleri bozabilir: confirm alanına \"major\" yazın")
		return
	}
	all, err := s.st.ListSites()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	want := map[int64]bool{}
	for _, id := range b.SiteIDs {
		want[id] = true
	}
	applied, skipped := []string{}, []string{}
	for _, st := range all {
		if !b.All && !want[st.ID] {
			continue
		}
		if st.Kind != "wordpress" {
			if !b.All {
				skipped = append(skipped, st.Domain+" (WordPress değil)")
			}
			continue
		}
		q := p
		q.SiteID = st.ID
		if err := s.st.SetWPPolicy(q, time.Now()); err != nil {
			skipped = append(skipped, st.Domain+" (kaydedilemedi)")
			continue
		}
		applied = append(applied, st.Domain)
	}
	for id := range want {
		found := false
		for _, st := range all {
			found = found || st.ID == id
		}
		if !found {
			skipped = append(skipped, "#"+strconv.FormatInt(id, 10)+" (site yok)")
		}
	}
	sort.Strings(applied)
	sort.Strings(skipped)
	s.audit(r, "wp.policy.bulk", fmt.Sprintf("%d site: %s", len(applied), policyText(p)))
	writeJSON(w, 200, map[string]any{"applied": applied, "skipped": skipped})
}

// StartWPPolicyScheduler checks the update policies once a minute.
func (s *Server) StartWPPolicyScheduler() {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for now := range t.C {
			s.runDueWPPolicies(now)
		}
	}()
}

// runDueWPPolicies runs the policies whose planned time has passed. A suspended site waits (it runs once after being
// resumed); a site that is not WordPress any more or was deleted is skipped. Returns how many were attempted.
func (s *Server) runDueWPPolicies(now time.Time) int {
	pols, err := s.st.ListWPPolicies()
	if err != nil {
		log.Printf("wp güncelleme zamanlayıcı: %v", err)
		return 0
	}
	n := 0
	for _, p := range pols {
		if !p.Due(now) {
			continue
		}
		site, err := s.st.SiteByID(p.SiteID)
		if err != nil || site.Kind != "wordpress" || site.Status == "suspended" {
			continue
		}
		n++
		_, _ = s.runWPPolicy(*site, p, "zamanlayıcı", "", now)
	}
	return n
}
