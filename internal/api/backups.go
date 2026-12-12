package api

import (
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func backupable(kind string) bool {
	return kind == "wordpress" || kind == "nextjs" || kind == "node" || kind == "static"
}

func (s *Server) backupSite(w http.ResponseWriter, r *http.Request) *store.Site {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return nil
	}
	site, err := s.st.SiteByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "site bulunamadı")
		return nil
	} else if err != nil {
		writeErr(w, 500, "hata")
		return nil
	}
	if !backupable(site.Kind) {
		writeErr(w, 400, "bu site türü için yedekleme yok")
		return nil
	}
	return site
}

func (s *Server) listBackups(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	l, err := s.prov.Backups(site.Domain)
	if err != nil {
		writeErr(w, 500, "yedekler okunamadı: "+err.Error())
		return
	}
	l = s.mergeRemote(site.Domain, l)
	writeJSON(w, 200, l)
}

func (s *Server) remoteOn() bool {
	r, err := s.prov.Remote(sites.RemoteOp{Op: "status"})
	return err == nil && r.Status != nil && r.Status.Configured
}

// mergeRemote adds the off-server copies to the local list. A remote outage never hides local backups.
func (s *Server) mergeRemote(domain string, local []sites.BackupInfo) []sites.BackupInfo {
	if local == nil {
		local = []sites.BackupInfo{}
	}
	if !s.remoteOn() {
		return local
	}
	rr, err := s.prov.Remote(sites.RemoteOp{Op: "list", Domain: domain})
	if err != nil {
		log.Printf("uzak yedek listesi %s: %v", domain, err)
		return local
	}
	idx := map[string]int{}
	for i := range local {
		idx[local[i].Name] = i
	}
	for _, b := range rr.Backups {
		if i, ok := idx[b.Name]; ok {
			local[i].Remote = true
			continue
		}
		local = append(local, b)
	}
	sort.Slice(local, func(i, j int) bool { return local[i].Name > local[j].Name })
	return local
}

// uploadRemote copies a fresh backup off the server. Failure is reported, never fatal to the backup.
func (s *Server) uploadRemote(domain, name string) (done bool, errMsg string) {
	if !s.remoteOn() {
		return false, ""
	}
	if s.backupJobsOn() { // iş olarak: bağlantı süresi sınırı yok, hareketsizlik ajanda kesilir (backupjob.go)
		return s.uploadRemoteJob(domain, name)
	}
	if _, err := s.prov.Remote(sites.RemoteOp{Op: "upload", Domain: domain, Name: name}); err != nil {
		return false, err.Error()
	}
	return true, ""
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var body struct {
		Scope string `json:"scope"` // all (default) | files | db
	}
	if err := decode(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if !sites.ValidBackupScope(body.Scope) {
		writeErr(w, 400, "scope: all, files veya db olmalı")
		return
	}
	if body.Scope == sites.BackupScopeDB && site.Kind != "wordpress" {
		writeErr(w, 400, "yalnız veritabanı yedeği yalnızca WordPress siteleri için")
		return
	}
	if s.backupJobsOn() { // arka plan işi: yanıt kısa sürede ya da 202 ile döner (backupjob.go)
		e, job, err := s.startBackupJob(site.Domain, sites.BackupOp{Job: sites.BackupJobBackup, Scope: body.Scope}, s.backupPost(userOf(r).Username, s.clientIP(r), site.Domain))
		if err != nil {
			s.audit(r, "backup.failed", site.Domain)
			writeErr(w, 500, "yedek alınamadı: "+err.Error())
			return
		}
		s.answerBackupJob(w, r, e, job)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(backupHTTPLimit)) // the server's write timeout is for small replies
	b, err := s.doBackupLocked(site.Domain, body.Scope)
	if err != nil {
		s.audit(r, "backup.failed", site.Domain)
		writeErr(w, 500, "yedek alınamadı: "+err.Error())
		return
	}
	s.audit(r, "backup.create", site.Domain+" "+b.Name)
	// the off-server copy is outside createMu (like the scheduler): a slow or stuck depot must not queue every other site
	// operation behind it
	up, uerr := s.uploadRemote(site.Domain, b.Name)
	b.Remote = up
	if uerr != "" {
		s.audit(r, "backup.remote.failed", site.Domain+" "+b.Name)
	} else if up {
		s.audit(r, "backup.remote", site.Domain+" "+b.Name)
	}
	writeJSON(w, 200, map[string]any{"name": b.Name, "size": b.Size, "created_at": b.CreatedAt, "local": b.Local, "scope": sites.BackupScopeOf(b.Name), "remote": up, "remote_error": uerr})
}

// backupHTTPLimit is how long the HTTP reply of a backup, restore or file restore may take: the agent allows such an
// operation up to 3 hours.
const backupHTTPLimit = 3*time.Hour + 20*time.Minute

type restoreReq struct {
	ConfirmDomain string `json:"confirm_domain"`
}

// restoreBackup overwrites the live site, so the caller must repeat the domain.
func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	name := r.PathValue("name")
	if !sites.ValidBackupName(name) {
		writeErr(w, 400, "geçersiz yedek adı")
		return
	}
	var body restoreReq
	if err := decode(r, &body); err != nil || !strings.EqualFold(strings.TrimSpace(body.ConfirmDomain), site.Domain) {
		writeErr(w, 400, "geri yüklemek mevcut siteyi değiştirir: confirm_domain alanına alan adını ("+site.Domain+") yazın")
		return
	}
	if s.backupJobsOn() {
		e, job, err := s.startBackupJob(site.Domain, sites.BackupOp{Job: sites.BackupJobRestore, Name: name}, s.restorePost(userOf(r).Username, s.clientIP(r), site.Domain, name))
		if err != nil {
			s.audit(r, "backup.restore.failed", site.Domain+" "+name)
			writeErr(w, 500, "geri yüklenemedi: "+err.Error())
			return
		}
		s.answerBackupJob(w, r, e, job)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(backupHTTPLimit))
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.Restore(site.Domain, name)
	if err != nil {
		s.audit(r, "backup.restore.failed", site.Domain+" "+name)
		writeErr(w, 500, "geri yüklenemedi: "+err.Error())
		return
	}
	s.audit(r, "backup.restore", site.Domain+" "+name)
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	name := r.PathValue("name")
	if !sites.ValidBackupName(name) {
		writeErr(w, 400, "geçersiz yedek adı")
		return
	}
	if err := s.prov.DeleteBackup(site.Domain, name); err != nil {
		writeErr(w, 500, "silinemedi: "+err.Error())
		return
	}
	if s.remoteOn() {
		if _, err := s.prov.Remote(sites.RemoteOp{Op: "delete", Domain: site.Domain, Name: name}); err != nil {
			writeErr(w, 500, "yerel kopya silindi ama uzak kopya silinemedi: "+err.Error())
			return
		}
	}
	s.audit(r, "backup.delete", site.Domain+" "+name)
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

// StartBackupSchedule backs up every site once per interval (first run after a short delay).
func (s *Server) StartBackupSchedule(interval time.Duration) {
	go func() {
		t := time.NewTimer(10 * time.Minute)
		for range t.C {
			s.backupAll()
			t.Reset(interval)
		}
	}()
}

func (s *Server) backupAll() {
	list, err := s.st.ListSites()
	if err != nil {
		log.Printf("zamanlı yedek: siteler okunamadı: %v", err)
		return
	}
	for _, site := range list {
		if !backupable(site.Kind) || site.Status == "suspended" { // askıdaki site yedeklenmez (havuz/servis kapalı)
			continue
		}
		if _, err := s.st.BackupScheduleOf(site.ID); err == nil { // kendi zamanlaması olan site genel varsayılana tabi değil
			continue
		}
		_, _ = s.scheduledBackup(site, sites.BackupScopeAll)
	}
}

type updateReq struct {
	Target string `json:"target"` // core | plugin | theme | all
	Slug   string `json:"slug,omitempty"`
}

// updateWP updates a WordPress site. It always backs up first and rolls back if the site breaks.
func (s *Server) updateWP(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b updateReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.WPUpdate(site.Domain, b.Target, b.Slug)
	if err != nil {
		s.audit(r, "wp.update.failed", site.Domain+" "+b.Target)
		writeJSON(w, 500, map[string]any{"error": "güncelleme başarısız: " + err.Error(), "steps": res.Steps})
		return
	}
	s.audit(r, "wp.update", site.Domain+" "+b.Target+" "+b.Slug)
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

// dbInfo / dbClean: WordPress database overview and a fixed set of safe maintenance actions.
func (s *Server) dbInfo(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.DB(site.Domain, "info")
	if err != nil {
		writeErr(w, 500, "veritabanı okunamadı: "+err.Error())
		return
	}
	writeJSON(w, 200, res.Info)
}

type dbCleanReq struct {
	Op string `json:"op"` // revisions | spam | trash | transients | optimize
}

func (s *Server) dbClean(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return
	}
	var b dbCleanReq
	if err := decode(r, &b); err != nil || !sites.DBOps[b.Op] || b.Op == "info" {
		writeErr(w, 400, "geçersiz işlem (revisions, spam, trash, transients, optimize)")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.DB(site.Domain, b.Op)
	if err != nil {
		s.audit(r, "db.clean.failed", site.Domain+" "+b.Op)
		writeJSON(w, 500, map[string]any{"error": "işlem başarısız: " + err.Error(), "steps": res.Steps})
		return
	}
	s.audit(r, "db.clean", site.Domain+" "+b.Op)
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

type cloneReq struct {
	Domain  string `json:"domain"`           // new domain
	Backup  string `json:"backup,omitempty"` // clone from this backup instead of the live site
	Staging bool   `json:"staging"`          // block search engines + password-protect
}

// cloneSite copies a WordPress site (live or from a backup) to a new domain, registered as a new site.
func (s *Server) cloneSite(w http.ResponseWriter, r *http.Request) {
	src := s.wpSite(w, r)
	if src == nil {
		return
	}
	var b cloneReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	dst, err := sites.ValidateDomain(b.Domain)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if b.Backup != "" && !sites.ValidBackupName(b.Backup) {
		writeErr(w, 400, "geçersiz yedek adı")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	if existing, _ := s.st.ListSites(); existing != nil {
		for _, e := range existing {
			if e.Domain == dst {
				writeErr(w, 409, "bu alan adı zaten ekli")
				return
			}
		}
	}
	res, err := s.prov.Clone(src.Domain, dst, b.Backup, b.Staging)
	if err != nil {
		s.audit(r, "site.clone.failed", src.Domain+" → "+dst)
		writeErr(w, 500, "klonlama başarısız: "+err.Error())
		return
	}
	site, err := s.st.CreateSite(dst, "wordpress", "active", 0, "", "")
	if err != nil {
		writeErr(w, 500, "site kaydedilemedi (sunucuda oluştu; elle silmeniz gerekebilir)")
		return
	}
	s.audit(r, "site.clone", src.Domain+" → "+dst)
	writeJSON(w, 201, map[string]any{"site": site, "steps": res.Steps, "credentials": res.Credentials})
}

type pushReq struct {
	TargetID      int64  `json:"target_id"`      // the live site that will be overwritten
	What          string `json:"what"`           // code | db | all
	ConfirmDomain string `json:"confirm_domain"` // must be the live site's domain
}

// pushSite publishes a staging site onto a live site. It overwrites the live site, so the caller
// must repeat the live domain; the live site is backed up first and rolled back on failure.
func (s *Server) pushSite(w http.ResponseWriter, r *http.Request) {
	src := s.wpSite(w, r)
	if src == nil {
		return
	}
	var b pushReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.What != "code" && b.What != "db" && b.What != "all" {
		writeErr(w, 400, "what: code, db veya all olmalı")
		return
	}
	dst, err := s.st.SiteByID(b.TargetID)
	if err != nil || dst.Kind != "wordpress" {
		writeErr(w, 400, "hedef site bulunamadı veya WordPress değil")
		return
	}
	if dst.ID == src.ID {
		writeErr(w, 400, "kaynak ve hedef aynı site")
		return
	}
	if !strings.EqualFold(strings.TrimSpace(b.ConfirmDomain), dst.Domain) {
		writeErr(w, 400, "bu işlem CANLI siteyi değiştirir: confirm_domain alanına hedef alan adını ("+dst.Domain+") yazın")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.Push(src.Domain, dst.Domain, b.What)
	if err != nil {
		s.audit(r, "site.push.failed", src.Domain+" → "+dst.Domain+" "+b.What)
		writeJSON(w, 500, map[string]any{"error": "aktarım başarısız: " + err.Error(), "steps": res.Steps})
		return
	}
	s.audit(r, "site.push", src.Domain+" → "+dst.Domain+" "+b.What)
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

// remote backup settings: configuring where backups go is a secret-bearing, exfiltration-capable
// action, so tokens (agents) may read the status but only a signed-in admin may change it.
func (s *Server) remoteStatus(w http.ResponseWriter, r *http.Request) {
	res, err := s.prov.Remote(sites.RemoteOp{Op: "status"})
	if err != nil || res.Status == nil {
		writeErr(w, 500, "durum okunamadı")
		return
	}
	writeJSON(w, 200, res.Status)
}

func (s *Server) remoteSet(w http.ResponseWriter, r *http.Request) {
	var c sites.RemoteConfig
	if err := decode(r, &c); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	res, err := s.prov.Remote(sites.RemoteOp{Op: "set", Config: &c})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	detail := c.Bucket
	if c.ClearPassphrase {
		detail += " (şifreleme kapatıldı)"
	}
	s.audit(r, "remote.set", detail)
	writeJSON(w, 200, res.Status)
}

func (s *Server) remoteClear(w http.ResponseWriter, r *http.Request) {
	if _, err := s.prov.Remote(sites.RemoteOp{Op: "clear"}); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.audit(r, "remote.clear", "")
	writeJSON(w, 200, map[string]string{"status": "cleared"})
}

func (s *Server) remoteTest(w http.ResponseWriter, r *http.Request) {
	if _, err := s.prov.Remote(sites.RemoteOp{Op: "test"}); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
