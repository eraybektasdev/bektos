package api

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// Yedek, geri yükleme, tekil geri yükleme ve uzak kopya ajanda arka plan işidir (BackupOp job_start / job_status).
// Ajan bağlantısı ya da tarayıcı isteği kopsa bile işlemin sonucu okunabilir; eskiden bağlantı koptuğunda ajan işi
// bitiriyor, kimse sonucu göremiyordu.
//
//	POST /sites/{id}/backups                        işi başlatır; iş bkFastWait içinde biterse eskisi gibi 200 + sonuç,
//	POST /sites/{id}/backups/{name}/restore         bitmezse 202 {job:{state:"running", id, step}}; aynı işlem yeniden
//	POST /sites/{id}/backups/{name}/restore-path    istenirse çalışan işe bağlanır
//	GET  /sites/{id}/backups/job[?id=...]           son işin durumu; "done" ise sonuç alanları da gövdededir
//	                                                (name/size/remote... ya da steps). state "none": ajan kayıt tutmuyor
//
// İşin bitişindeki panel adımları (denetim kaydı, uzak kopyanın yüklenmesi) isteğin değil, site başına tek izleyici
// gorutininindir: sayfa kapansa da çalışır. Panel yeniden başlarsa izleyici kaybolur: iş ajanda biter ve GET ile
// okunur, ama o işin denetim kaydı ve uzak kopyası PANELCE YAZILMAZ/YÜKLENMEZ (yedek yerelde durur; "Uzağa yükle"
// henüz arayüzde yok, bir sonraki zamanlı yedekten sonra yeniden denenir).
var (
	bkFastWait  = 20 * time.Second // POST'un işi beklediği süre
	bkPollEvery = time.Second      // izleyicinin ajanı yoklama aralığı
	bkWatchMax  = 48 * time.Hour   // izleyicinin üst sınırı (uzak yükleme ilerledikçe sürebilir, ajan "hareketsiz" sayınca keser)
)

// backupJobSupport: sağlayıcı yedek işlerini biliyorsa (ajan istemcisi); değilse eski eşzamanlı yol çalışır.
type backupJobSupport interface{ SupportsBackupJobs() bool }

func (s *Server) backupJobsOn() bool {
	b, ok := s.prov.(backupJobSupport)
	return ok && b.SupportsBackupJobs()
}

// bkFinal: iş bittikten ve panel adımları yapıldıktan sonraki sonuç.
type bkFinal struct {
	job  sites.BackupJob
	body map[string]any // eşzamanlı çağrının döneceği gövde (başarıda)
	err  string         // başarısızlıkta kullanıcıya gösterilen ileti
}

type bkEntry struct {
	id    string
	done  chan struct{}
	final *bkFinal // done kapanmadan önce yazılır
}

type bkWatch struct {
	mu sync.Mutex
	m  map[string]*bkEntry // alan adı -> o sitenin son izlenen işi
}

func (w *bkWatch) get(domain string) *bkEntry {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.m[domain]
}

// bkPost, iş bittiğinde (done/failed/none) panelin yapacağı işi yürütür ve kullanıcıya dönecek sonucu verir.
type bkPost func(j sites.BackupJob) (body map[string]any, errMsg string)

// startBackupJob ajanda işi başlatır (ya da özdeş çalışan işe bağlanır) ve izleyicisini kurar.
func (s *Server) startBackupJob(domain string, op sites.BackupOp, post bkPost) (*bkEntry, *sites.BackupJob, error) {
	op.Op = "job_start"
	res, err := s.prov.BackupAdmin(domain, op)
	if err != nil {
		return nil, nil, err
	}
	if res.Job == nil {
		return nil, nil, errNoJob
	}
	job := res.Job
	s.bkw.mu.Lock()
	if s.bkw.m == nil {
		s.bkw.m = map[string]*bkEntry{}
	}
	if e := s.bkw.m[domain]; e != nil && e.id == job.ID {
		s.bkw.mu.Unlock()
		return e, job, nil // aynı iş: izleyici zaten var
	}
	e := &bkEntry{id: job.ID, done: make(chan struct{})}
	s.bkw.m[domain] = e
	s.bkw.mu.Unlock()
	s.notifyWG.Add(1)
	go func() {
		defer s.notifyWG.Done()
		s.watchBackupJob(domain, e, post)
	}()
	return e, job, nil
}

type bkErr string

func (e bkErr) Error() string { return string(e) }

const errNoJob = bkErr("ajan arka plan işi başlatmadı")

// watchBackupJob işi bitene kadar ajanı yoklar, bitince panel adımlarını yapar ve sonucu kaydeder.
func (s *Server) watchBackupJob(domain string, e *bkEntry, post bkPost) {
	deadline := time.Now().Add(bkWatchMax)
	errs := 0
	last := sites.BackupJob{ID: e.id, Domain: domain, State: "failed", Error: "iş durumu ajandan okunamadı"}
	for time.Now().Before(deadline) {
		res, err := s.prov.BackupAdmin(domain, sites.BackupOp{Op: "job_status", JobID: e.id})
		if err != nil || res.Job == nil {
			if errs++; errs >= 5 { // ajan kısa süre yanıt vermeyebilir; sürekli yanıtsızsa vazgeç
				break
			}
		} else {
			errs = 0
			last = *res.Job
			if last.State != "running" {
				break
			}
		}
		time.Sleep(bkPollEvery)
	}
	if last.State == "running" { // üst sınıra ya da hataya takıldı
		last.State, last.Error = "failed", "iş durumu ajandan okunamadı (izleme sona erdi); sonucu yedek listesinden kontrol edin"
	}
	body, msg := post(last)
	e.final = &bkFinal{job: last, body: body, err: msg}
	close(e.done)
}

// answerBackupJob: POST yanıtı. Bitmişse eşzamanlı çağrının cevabı, sürüyorsa 202.
func (s *Server) answerBackupJob(w http.ResponseWriter, r *http.Request, e *bkEntry, job *sites.BackupJob) {
	select {
	case <-e.done:
		writeBackupFinal(w, e.final, 200)
	case <-time.After(bkFastWait):
		writeJSON(w, 202, map[string]any{"job": job})
	case <-r.Context().Done(): // istemci vazgeçti; iş ve izleyici sürer
	}
}

func writeBackupFinal(w http.ResponseWriter, f *bkFinal, okCode int) {
	if f.err != "" {
		writeErr(w, 500, f.err)
		return
	}
	writeJSON(w, okCode, f.body)
}

// backupJobStatus: GET /sites/{id}/backups/job
func (s *Server) backupJobStatus(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	if !s.backupJobsOn() {
		writeErr(w, 404, "yedek işi durumu bu sunucuda tutulmuyor")
		return
	}
	id := r.URL.Query().Get("id")
	if id != "" && !sites.ValidBackupJobID(id) {
		writeErr(w, 400, "geçersiz iş kimliği")
		return
	}
	// panelin kendi kaydı (panel adımları bitmiş sonuç) ajanın ham kaydından önce gelir
	if e := s.bkw.get(site.Domain); e != nil && (id == "" || id == e.id) {
		select {
		case <-e.done:
			out := map[string]any{"job": e.final.job}
			for k, v := range e.final.body {
				out[k] = v
			}
			if e.final.err != "" {
				out["error"] = e.final.err
			}
			writeJSON(w, 200, out)
			return
		default: // izleyici hâlâ çalışıyor (iş sürüyor ya da panel adımları yapılıyor): ajandan taze durum
		}
	}
	res, err := s.prov.BackupAdmin(site.Domain, sites.BackupOp{Op: "job_status", JobID: id})
	if err != nil || res.Job == nil {
		msg := "iş durumu okunamadı"
		if err != nil {
			msg += ": " + err.Error()
		}
		writeErr(w, 502, msg)
		return
	}
	out := map[string]any{"job": res.Job}
	if res.Job.State == "done" { // izleyici yok (panel yeniden başlamış) ya da adımlarını yapıyor: ajanın sonucunu ver
		for k, v := range jobBody(*res.Job) {
			out[k] = v
		}
	}
	writeJSON(w, 200, out)
}

// jobBody: biten işin eşzamanlı çağrıdaki cevabıyla aynı alanlar (panel adımları olmadan).
func jobBody(j sites.BackupJob) map[string]any {
	switch j.Kind {
	case sites.BackupJobBackup:
		if j.Backup != nil {
			b := j.Backup
			return map[string]any{"name": b.Name, "size": b.Size, "created_at": b.CreatedAt, "local": b.Local, "scope": sites.BackupScopeOf(b.Name), "remote": false, "remote_error": ""}
		}
	case sites.BackupJobRestore, sites.BackupJobRestorePath:
		return map[string]any{"steps": j.Steps}
	}
	return map[string]any{}
}

// --- işlem başına panel adımları ---

func (s *Server) backupPost(actor, ip string, domain string) bkPost {
	return func(j sites.BackupJob) (map[string]any, string) {
		if j.State != "done" || j.Backup == nil {
			s.st.AuditIP(actor, "backup.failed", domain, ip)
			return nil, "yedek alınamadı: " + failText(j)
		}
		b := *j.Backup
		s.st.AuditIP(actor, "backup.create", domain+" "+b.Name, ip)
		// uzak kopya da ajanda iştir ve ilerledikçe sürer; sonuç yedeğin kendisini bozmaz
		up, uerr := s.uploadRemote(domain, b.Name)
		b.Remote = up
		if uerr != "" {
			s.st.AuditIP(actor, "backup.remote.failed", domain+" "+b.Name, ip)
		} else if up {
			s.st.AuditIP(actor, "backup.remote", domain+" "+b.Name, ip)
		}
		return map[string]any{"name": b.Name, "size": b.Size, "created_at": b.CreatedAt, "local": b.Local, "scope": sites.BackupScopeOf(b.Name), "remote": up, "remote_error": uerr}, ""
	}
}

func (s *Server) restorePost(actor, ip, domain, name string) bkPost {
	return func(j sites.BackupJob) (map[string]any, string) {
		if j.State != "done" {
			s.st.AuditIP(actor, "backup.restore.failed", domain+" "+name, ip)
			return nil, "geri yüklenemedi: " + failText(j)
		}
		s.st.AuditIP(actor, "backup.restore", domain+" "+name, ip)
		return map[string]any{"steps": j.Steps}, ""
	}
}

func (s *Server) restorePathPost(actor, ip, domain, name, path string) bkPost {
	return func(j sites.BackupJob) (map[string]any, string) {
		if j.State != "done" {
			s.st.AuditIP(actor, "backup.restore_path.failed", domain+" "+name+" "+clip(path, 200), ip)
			return nil, "geri yüklenemedi: " + failText(j)
		}
		s.st.AuditIP(actor, "backup.restore_path", domain+" "+name+" "+clip(path, 200), ip)
		return map[string]any{"steps": j.Steps}, ""
	}
}

func failText(j sites.BackupJob) string {
	if j.State == "none" {
		return "ajan bu işi tanımıyor (ajan yeniden başlamış olabilir); sonucu yedek listesinden ve siteden kontrol edin"
	}
	if strings.TrimSpace(j.Error) == "" {
		return "bilinmeyen hata"
	}
	return j.Error
}

// uploadRemoteJob: uzak kopyayı ajanda iş olarak yükletir ve bitmesini bekler. Ajan "hareketsiz" (bayt akmıyor) sayana
// kadar sürer; sabit bir süre sınırı yoktur.
func (s *Server) uploadRemoteJob(domain, name string) (bool, string) {
	res, err := s.prov.BackupAdmin(domain, sites.BackupOp{Op: "job_start", Job: sites.BackupJobUpload, Name: name})
	if err != nil {
		return false, err.Error()
	}
	if res.Job == nil {
		return false, errNoJob.Error()
	}
	id := res.Job.ID
	deadline := time.Now().Add(bkWatchMax)
	errs := 0
	for time.Now().Before(deadline) {
		st, err := s.prov.BackupAdmin(domain, sites.BackupOp{Op: "job_status", Job: sites.BackupJobUpload, JobID: id})
		if err != nil || st.Job == nil {
			if errs++; errs >= 5 {
				return false, "uzak kopya durumu ajandan okunamadı; yedek yerelde duruyor, uzak listeden kontrol edin"
			}
		} else {
			errs = 0
			switch st.Job.State {
			case "done":
				return true, ""
			case "failed":
				return false, failText(*st.Job)
			case "none":
				return false, "uzak kopya işinin kaydı bulunamadı (ajan yeniden başlamış olabilir); uzak listeden kontrol edin"
			}
		}
		time.Sleep(bkPollEvery)
	}
	return false, "uzak kopya izleme süresi doldu; uzak listeden kontrol edin"
}
