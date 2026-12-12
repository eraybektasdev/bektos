package api

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Yedek zamanlama, kapsam, saklama, arşiv gezintisi, tekil geri yükleme ve indirme.

// doBackup takes one backup of the given scope. "all" goes through the plain Backup call.
func (s *Server) doBackup(domain, scope string) (sites.BackupInfo, error) {
	if sites.NormBackupScope(scope) == sites.BackupScopeAll {
		return s.prov.Backup(domain)
	}
	res, err := s.prov.BackupAdmin(domain, sites.BackupOp{Op: "create", Scope: scope})
	if err != nil {
		return sites.BackupInfo{}, err
	}
	if res.Backup == nil {
		return sites.BackupInfo{}, errors.New("yedek bilgisi alınamadı")
	}
	return *res.Backup, nil
}

// doBackupLocked is doBackup under createMu. The lock is released by a defer: a panic in the provisioner (the panel's
// net/http recovers handler panics, the scheduler's goroutine would take the whole panel down) must not leave createMu
// held, which would freeze every site creation, restore and suspension afterwards.
func (s *Server) doBackupLocked(domain, scope string) (sites.BackupInfo, error) {
	s.createMu.Lock()
	defer s.createMu.Unlock()
	return s.doBackup(domain, scope)
}

// scheduledBackup: one unattended backup of a site (audit under the scheduler's name, remote copy, failure event).
func (s *Server) scheduledBackup(site store.Site, scope string) (name string, err error) {
	b, err := s.doBackupLocked(site.Domain, scope)
	if err != nil {
		log.Printf("zamanlı yedek %s: %v", site.Domain, err)
		s.st.Audit("zamanlayıcı", "backup.failed", site.Domain)
		s.emit(Event{Kind: "backup_failed", Level: "crit", Site: site.Domain, Title: "Otomatik yedek başarısız: " + site.Domain, Body: err.Error()})
		return "", err
	}
	s.st.Audit("zamanlayıcı", "backup.create", site.Domain+" "+b.Name)
	if _, uerr := s.uploadRemote(site.Domain, b.Name); uerr != "" {
		log.Printf("uzak yedek %s: %v", site.Domain, uerr)
		s.st.Audit("zamanlayıcı", "backup.remote.failed", site.Domain+" "+b.Name)
		s.emit(Event{Kind: "backup_failed", Level: "warn", Site: site.Domain, Title: "Uzak yedek yüklenemedi: " + site.Domain, Body: uerr})
	}
	return b.Name, nil
}

// StartBackupScheduler checks the per-site schedules once a minute.
func (s *Server) StartBackupScheduler() {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for now := range t.C {
			s.runDueBackups(now)
		}
	}()
}

// runDueBackups takes the backups whose planned time has passed. A site with a schedule row follows only its row
// (the global daily default skips it). Suspended sites wait: they run once after being resumed. Returns how many
// backups were attempted.
func (s *Server) runDueBackups(now time.Time) int {
	scheds, err := s.st.ListBackupSchedules()
	if err != nil {
		log.Printf("yedek zamanlayıcı: %v", err)
		return 0
	}
	n := 0
	for _, sc := range scheds {
		if !sc.Due(now) {
			continue
		}
		site, err := s.st.SiteByID(sc.SiteID)
		if err != nil || !backupable(site.Kind) || site.Status == "suspended" {
			continue
		}
		n++
		name, berr := s.scheduledBackup(*site, sc.Scope)
		msg := ""
		if berr != nil {
			msg = berr.Error()
		}
		if err := s.st.MarkBackupRun(sc.SiteID, now, berr == nil, name, msg); err != nil {
			log.Printf("yedek zamanlayıcı: sonuç yazılamadı: %v", err)
		}
	}
	return n
}

type scheduleView struct {
	store.BackupSchedule
	Configured bool       `json:"configured"`  // false: site genel varsayılana tabi
	GlobalAuto bool       `json:"global_auto"` // yapılandırılmamış siteler günlük otomatik yedekleniyor mu
	NextRun    *time.Time `json:"next_run,omitempty"`
}

func (s *Server) viewOf(site *store.Site) (scheduleView, error) {
	sc, err := s.st.BackupScheduleOf(site.ID)
	v := scheduleView{GlobalAuto: s.AutoBackup}
	switch {
	case errors.Is(err, store.ErrNotFound):
		v.BackupSchedule = store.DefaultBackupSchedule(site.ID)
	case err != nil:
		return v, err
	default:
		v.BackupSchedule, v.Configured = sc, true
	}
	if v.Enabled {
		n := v.NextSlot(time.Now())
		v.NextRun = &n
	}
	return v, nil
}

func (s *Server) scheduleGet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	v, err := s.viewOf(site)
	if err != nil {
		writeErr(w, 500, "zamanlama okunamadı")
		return
	}
	writeJSON(w, 200, v)
}

type scheduleReq struct {
	Enabled      bool   `json:"enabled"`
	Freq         string `json:"freq"`
	Every        int    `json:"every"`
	Hour         int    `json:"hour"`
	Minute       int    `json:"minute"`
	Weekday      int    `json:"weekday"`
	Scope        string `json:"scope"`
	Keep         int    `json:"keep"`
	ConfirmPrune bool   `json:"confirm_prune"`
}

// schedulePut stores the schedule and the retention. Lowering the retention below the number of archives on disk
// deletes the oldest ones at the next backup, so the caller must confirm that (confirm_prune).
func (s *Server) schedulePut(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b scheduleReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	sc := store.BackupSchedule{SiteID: site.ID, Enabled: b.Enabled, Freq: b.Freq, Every: b.Every, Hour: b.Hour, Minute: b.Minute,
		Weekday: b.Weekday, Scope: b.Scope, Keep: b.Keep}
	if sc.Freq == "" {
		sc.Freq = store.SchedDaily
	}
	if sc.Freq == store.SchedHourly && sc.Every == 0 {
		sc.Every = 1
	}
	if err := sc.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if sc.Scope == sites.BackupScopeDB && site.Kind != "wordpress" {
		writeErr(w, 400, "yalnız veritabanı yedeği yalnızca WordPress siteleri için")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	if !b.ConfirmPrune { // only look at the disk when the caller has not already accepted a prune
		if list, err := s.prov.Backups(site.Domain); err == nil {
			local := 0
			for _, x := range list {
				if x.Local {
					local++
				}
			}
			if local > sc.Keep && !b.ConfirmPrune {
				writeJSON(w, 409, map[string]any{"error": fmt.Sprintf("sunucuda %d yedek var; saklama sayısını %d yaparsanız bir sonraki yedekte en eski %d yedek silinir. Onaylamak için confirm_prune: true gönderin", local, sc.Keep, local-sc.Keep),
					"confirm_required": "prune", "will_delete": local - sc.Keep})
				return
			}
		}
	}
	if _, err := s.prov.BackupAdmin(site.Domain, sites.BackupOp{Op: "set_keep", Keep: sc.Keep}); err != nil {
		writeErr(w, 500, "saklama ayarı yazılamadı: "+err.Error())
		return
	}
	if err := s.st.SetBackupSchedule(sc, time.Now()); err != nil {
		writeErr(w, 500, "zamanlama kaydedilemedi")
		return
	}
	state := "kapalı"
	if sc.Enabled {
		state = fmt.Sprintf("%s h%d:%02d g%d/%d kapsam=%s", sc.Freq, sc.Hour, sc.Minute, sc.Weekday, sc.Every, sc.Scope)
	}
	s.audit(r, "backup.schedule", fmt.Sprintf("%s %s saklama=%d", site.Domain, state, sc.Keep))
	v, err := s.viewOf(site)
	if err != nil {
		writeErr(w, 500, "zamanlama okunamadı")
		return
	}
	writeJSON(w, 200, v)
}

// backupFiles lists one folder level inside an archive (names only; no file content leaves the server).
func (s *Server) backupFiles(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	name := r.PathValue("name")
	op := sites.BackupOp{Op: "entries", Name: name, Path: r.URL.Query().Get("path")}
	if err := sites.ValidateBackupOp(op); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	res, err := s.prov.BackupAdmin(site.Domain, op)
	if err != nil {
		writeErr(w, 500, "yedek içeriği okunamadı: "+err.Error())
		return
	}
	if res.Entries == nil {
		res.Entries = []sites.BackupEntry{}
	}
	writeJSON(w, 200, map[string]any{"entries": res.Entries, "truncated": res.Truncated, "scope": res.Scope})
}

type restorePathReq struct {
	Path          string `json:"path"`
	ConfirmDomain string `json:"confirm_domain"`
}

// restorePath puts one file or folder of an archive back into the live site; the caller must repeat the domain.
func (s *Server) restorePath(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	if site.Kind != "wordpress" && site.Kind != "static" {
		writeErr(w, 400, "tekil dosya geri yükleme yalnızca WordPress ve statik siteler için")
		return
	}
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return
	}
	name := r.PathValue("name")
	var b restorePathReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	op := sites.BackupOp{Op: "restore_path", Name: name, Path: b.Path}
	if err := sites.ValidateBackupOp(op); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !strings.EqualFold(strings.TrimSpace(b.ConfirmDomain), site.Domain) {
		writeErr(w, 400, "geri yüklemek yedekteki dosyanın üzerine yazar: confirm_domain alanına alan adını ("+site.Domain+") yazın")
		return
	}
	if s.backupJobsOn() {
		e, job, err := s.startBackupJob(site.Domain, sites.BackupOp{Job: sites.BackupJobRestorePath, Name: name, Path: b.Path},
			s.restorePathPost(userOf(r).Username, s.clientIP(r), site.Domain, name, b.Path))
		if err != nil {
			s.audit(r, "backup.restore_path.failed", site.Domain+" "+name+" "+clip(b.Path, 200))
			writeErr(w, 500, "geri yüklenemedi: "+err.Error())
			return
		}
		s.answerBackupJob(w, r, e, job)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(backupHTTPLimit))
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.BackupAdmin(site.Domain, op)
	if err != nil {
		s.audit(r, "backup.restore_path.failed", site.Domain+" "+name+" "+clip(b.Path, 200))
		writeErr(w, 500, "geri yüklenemedi: "+err.Error())
		return
	}
	s.audit(r, "backup.restore_path", site.Domain+" "+name+" "+clip(b.Path, 200))
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

// downloadBackup streams an archive. It holds database passwords and .env files, so it is limited to a signed-in
// browser session (not API tokens, not the read-only viewer role).
func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	name := r.PathValue("name")
	if !sites.ValidBackupName(name) {
		writeErr(w, 400, "geçersiz yedek adı")
		return
	}
	rc, size, err := s.prov.BackupOpen(site.Domain, name)
	if err != nil {
		writeErr(w, 500, "yedek açılamadı: "+err.Error())
		return
	}
	defer rc.Close()
	s.audit(r, "backup.download", site.Domain+" "+name)
	h := w.Header()
	h.Set("Content-Type", "application/gzip")
	h.Set("Content-Length", fmt.Sprint(size))
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(site.Domain+"-"+name))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) // the server's write timeout is for small replies
	n, err := io.Copy(w, rc)
	if err != nil || n != size { // never let a short copy pass as a complete archive
		log.Printf("yedek indirme %s %s: %d/%d bayt: %v", site.Domain, name, n, size, err)
		panic(http.ErrAbortHandler)
	}
}
