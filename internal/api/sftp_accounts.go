package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Ek SFTP hesapları: site başına birden fazla, klasöre kilitli (chroot), parola ve/veya anahtarlı, salt okunur
// olabilen, kotalı hesap (bkz. docs/sftp.md). Ana SFTP girişi (sftp.go) aynen durur. Yazma işlemleri yalnız tarayıcı
// oturumuyla yapılır (parola yanıtta bir kez gösterilir); token yalnız listeyi okuyabilir. Parola ve anahtar denetim
// kaydına hiç yazılmaz.

func (s *Server) sftpxCall(w http.ResponseWriter, r *http.Request, site *store.Site, op sites.ExtOp, audit, detail string) {
	op.Domain = site.Domain
	if op.Op != "sftpx.list" && site.Status == "suspended" {
		switch op.Op {
		case "sftpx.add", "sftpx.update", "sftpx.password", "sftpx.key": // kapatmak ve silmek serbest
			writeErr(w, 400, "site askıda; önce geri açın")
			return
		}
	}
	rr, err := s.prov.Ext(op)
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", site.Domain+" "+detail)
		}
		writeErr(w, 400, err.Error())
		return
	}
	var res sites.SFTPAccountsResult
	if len(rr.Data) > 0 {
		_ = json.Unmarshal(rr.Data, &res)
	}
	if res.Accounts == nil {
		res.Accounts = []sites.SFTPAccountInfo{}
	}
	if res.Max == 0 {
		res.Max = sites.MaxSFTPAccounts
	}
	if res.Port == 0 {
		res.Port = 22
	}
	if audit != "" {
		s.audit(r, audit, site.Domain+" "+detail)
	}
	w.Header().Set("Cache-Control", "no-store")
	out := map[string]any{
		"ssh_installed": res.SSHInstalled, "port": res.Port, "accounts": res.Accounts, "account": res.Account,
		"dirs": res.Dirs, "max": res.Max, "steps": rr.Steps, "suspended": site.Status == "suspended",
	}
	if res.Password != "" { // only add / password answers carry it
		out["password"] = res.Password
	}
	writeJSON(w, 200, out)
}

func (s *Server) sftpxList(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	s.sftpxCall(w, r, site, sites.ExtOp{Op: "sftpx.list"}, "", "")
}

type sftpxBody struct {
	Name     string  `json:"name"`
	Dir      *string `json:"dir"`
	Auth     string  `json:"auth"`
	Key      string  `json:"key"`
	ReadOnly *bool   `json:"read_only"`
	QuotaMB  *int    `json:"quota_mb"`
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Server) sftpxAdd(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b sftpxBody
	if err := decode(r, &b); err != nil || b.Dir == nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.Auth == "" {
		b.Auth = "password"
	}
	quota, ro := 0, false
	if b.QuotaMB != nil {
		quota = *b.QuotaMB
	}
	if b.ReadOnly != nil {
		ro = *b.ReadOnly
	}
	if !s.sftpxValid(w, b.Name, *b.Dir, quota, b.Auth, b.Key) {
		return
	}
	op := sites.ExtOp{Op: "sftpx.add", Str: map[string]string{"name": b.Name, "dir": *b.Dir, "auth": b.Auth, "key": b.Key}, Num: map[string]int{"read_only": b2i(ro), "quota_mb": quota}}
	s.sftpxCall(w, r, site, op, "sftp.account.add", fmt.Sprintf("%s dir=%s ro=%v quota=%d auth=%s", b.Name, *b.Dir, ro, quota, b.Auth))
}

func (s *Server) sftpxValid(w http.ResponseWriter, name, dir string, quota int, auth, key string) bool {
	if _, err := sites.ValidateSFTPAccountName(name); err != nil {
		writeErr(w, 400, err.Error())
		return false
	}
	if _, err := sites.ValidateSFTPDir(dir); err != nil {
		writeErr(w, 400, err.Error())
		return false
	}
	if err := sites.ValidateSFTPQuota(quota); err != nil {
		writeErr(w, 400, err.Error())
		return false
	}
	if err := sites.ValidateSFTPAuth(auth); err != nil {
		writeErr(w, 400, err.Error())
		return false
	}
	if auth != "password" {
		if _, err := sites.NormalizePublicKey(key); err != nil {
			writeErr(w, 400, err.Error())
			return false
		}
	}
	return true
}

// sftpxNamed resolves the {name} of the path and the site; false when the response was written.
func (s *Server) sftpxNamed(w http.ResponseWriter, r *http.Request) (*store.Site, string, bool) {
	site := s.backupSite(w, r)
	if site == nil {
		return nil, "", false
	}
	name, err := sites.ValidateSFTPAccountName(r.PathValue("name"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return nil, "", false
	}
	return site, name, true
}

func (s *Server) sftpxUpdate(w http.ResponseWriter, r *http.Request) {
	site, name, ok := s.sftpxNamed(w, r)
	if !ok {
		return
	}
	var b sftpxBody
	if err := decode(r, &b); err != nil || (b.Dir == nil && b.ReadOnly == nil && b.QuotaMB == nil) {
		writeErr(w, 400, "geçersiz istek: dir, read_only ya da quota_mb verin")
		return
	}
	op := sites.ExtOp{Op: "sftpx.update", Str: map[string]string{"name": name}, Num: map[string]int{}}
	detail := name
	if b.Dir != nil {
		if _, err := sites.ValidateSFTPDir(*b.Dir); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		op.Str["dir"] = *b.Dir
		detail += " dir=" + *b.Dir
	}
	if b.ReadOnly != nil {
		op.Num["read_only"] = b2i(*b.ReadOnly)
		detail += fmt.Sprintf(" ro=%v", *b.ReadOnly)
	}
	if b.QuotaMB != nil {
		if err := sites.ValidateSFTPQuota(*b.QuotaMB); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		op.Num["quota_mb"] = *b.QuotaMB
		detail += fmt.Sprintf(" quota=%d", *b.QuotaMB)
	}
	s.sftpxCall(w, r, site, op, "sftp.account.update", detail)
}

func (s *Server) sftpxPassword(w http.ResponseWriter, r *http.Request) {
	site, name, ok := s.sftpxNamed(w, r)
	if !ok {
		return
	}
	s.sftpxCall(w, r, site, sites.ExtOp{Op: "sftpx.password", Str: map[string]string{"name": name}}, "sftp.account.password", name)
}

func (s *Server) sftpxKeySet(w http.ResponseWriter, r *http.Request) {
	site, name, ok := s.sftpxNamed(w, r)
	if !ok {
		return
	}
	var b struct {
		Key string `json:"key"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, err := sites.NormalizePublicKey(b.Key); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.sftpxCall(w, r, site, sites.ExtOp{Op: "sftpx.key", Str: map[string]string{"name": name, "key": b.Key}}, "sftp.account.key.set", name)
}

func (s *Server) sftpxKeyClear(w http.ResponseWriter, r *http.Request) {
	site, name, ok := s.sftpxNamed(w, r)
	if !ok {
		return
	}
	s.sftpxCall(w, r, site, sites.ExtOp{Op: "sftpx.keyclear", Str: map[string]string{"name": name}}, "sftp.account.key.clear", name)
}

func (s *Server) sftpxDelete(w http.ResponseWriter, r *http.Request) {
	site, name, ok := s.sftpxNamed(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("confirm") != name {
		writeErr(w, 400, "silmeyi onaylamak için hesap adını tam yazın (confirm)")
		return
	}
	s.sftpxCall(w, r, site, sites.ExtOp{Op: "sftpx.delete", Str: map[string]string{"name": name}}, "sftp.account.delete", name)
}

// sftpQuotaEvery: kota denetim aralığı (BEKTOS_WATCH_EVERY verilmişse uçtan uca testler için o kadar).
const sftpQuotaEvery = 10 * time.Minute

// watchSFTPQuota kotası olan SFTP hesaplarının kullanımını denetler; sınırı geçen hesap yazmaya kapanır (silmek serbest),
// altına inince açılır. Her geçiş denetim kaydına ve bildirim olayına (sftp_quota) yazılır.
func (s *Server) watchSFTPQuota(now time.Time) {
	every := sftpQuotaEvery
	if os.Getenv("BEKTOS_WATCH_EVERY") != "" {
		every, _ = watchInterval()
	}
	s.watch.mu.Lock()
	if !s.watch.sftpLast.IsZero() && now.Sub(s.watch.sftpLast) < every {
		s.watch.mu.Unlock()
		return
	}
	s.watch.sftpLast = now
	s.watch.mu.Unlock()
	rr, err := s.prov.Ext(sites.ExtOp{Op: "sftpx.sweep"})
	if err != nil || len(rr.Data) == 0 {
		return
	}
	var ev []sites.SFTPQuotaEvent
	if json.Unmarshal(rr.Data, &ev) != nil {
		return
	}
	for _, e := range ev {
		detail := fmt.Sprintf("%s %s %d/%d MB", e.Domain, e.Name, e.UsedMB, e.QuotaMB)
		if e.Over {
			s.st.AuditIP("system", "sftp.quota.exceeded", detail, "")
			s.emit(Event{Kind: "sftp_quota", Level: "warn", Site: e.Domain, Title: fmt.Sprintf("SFTP kotası doldu: %s / %s", e.Domain, e.Name),
				Body:   fmt.Sprintf("%d MB kullanıldı (kota %d MB). Hesap yazmaya kapatıldı; dosya silerek yer açılabilir ya da kota SFTP hesapları ekranından artırılabilir.", e.UsedMB, e.QuotaMB),
				Dedupe: "sftpq:" + e.Domain + ":" + e.Name, DedupeFor: time.Hour})
		} else {
			s.st.AuditIP("system", "sftp.quota.ok", detail, "")
		}
	}
}
