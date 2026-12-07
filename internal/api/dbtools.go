package api

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Veritabanı araçları (WordPress siteleri): tablo bakımı, SQL dökümü indirme/yükleme, yetki matrisi, uzaktan erişim izin
// listesi. Serbest SQL yoktur: her işlem tiplenmiştir, ajan adları canlı veritabanına karşı doğrular. Yüklenen döküm ajanda
// root ile değil, yalnız hedef veritabanına yetkili geçici bir kullanıcıyla çalışır.

func dbToolLimits() map[string]int {
	return map[string]int{"maintain_tables": sites.MaxMaintTables, "remote_entries": sites.MaxRemoteEntries, "upload_bytes": sites.MaxSQLUpload}
}

// dbSelOf reads the database selector ("" or "main" = the site's main database, else the additional database's name).
func dbSelOf(w http.ResponseWriter, r *http.Request, v string) (string, bool) {
	k, err := sites.NormDBSel(strings.TrimSpace(v))
	if err != nil {
		writeErr(w, 400, err.Error())
		return "", false
	}
	if k == "main" {
		return "", true
	}
	return k, true
}

func (s *Server) dbToolsRun(w http.ResponseWriter, r *http.Request, site *store.Site, op sites.DBToolOp, audit, detail string) (sites.DBToolResult, bool) {
	res, err := s.prov.DBTools(site.Domain, op)
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", site.Domain+" "+detail)
		}
		writeJSON(w, 400, map[string]any{"error": err.Error(), "steps": res.Steps})
		return res, false
	}
	if audit != "" {
		s.audit(r, audit, site.Domain+" "+detail) // never the generated password
	}
	return res, true
}

func (s *Server) dbWritable(w http.ResponseWriter, site *store.Site) bool {
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return false
	}
	return true
}

// dbTablesGet: GET /sites/{id}/db/tables?db=
func (s *Server) dbTablesGet(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	db, ok := dbSelOf(w, r, r.URL.Query().Get("db"))
	if !ok {
		return
	}
	res, err := s.prov.DBTools(site.Domain, sites.DBToolOp{Op: "tables", DB: db})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if res.Tables == nil {
		res.Tables = []sites.DBTableInfo{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"db": res.DB, "tables": res.Tables, "limits": dbToolLimits()})
}

// dbMaintain: POST /sites/{id}/db/maintain {db, action, tables, confirm_domain}. Repair rewrites data files and can drop unreadable
// rows, so it asks for the domain; the agent takes a backup first.
func (s *Server) dbMaintain(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		DB            string   `json:"db"`
		Action        string   `json:"action"`
		Tables        []string `json:"tables"`
		ConfirmDomain string   `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	db, ok := dbSelOf(w, r, b.DB)
	if !ok {
		return
	}
	op := sites.DBToolOp{Op: "maintain", DB: db, Action: b.Action, Tables: b.Tables}
	if err := sites.ValidateDBToolOp(op); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.dbWritable(w, site) {
		return
	}
	if b.Action == "repair" && !needConfirm(w, site, b.ConfirmDomain, "onarım tablo dosyalarını yeniden yazar ve okunamayan satırları silebilir (önce otomatik yedek alınır)") {
		return
	}
	scope := "tüm tablolar"
	if len(b.Tables) > 0 {
		scope = fmt.Sprintf("%d tablo", len(b.Tables))
	}
	res, ok := s.dbToolsRun(w, r, site, op, "db.maintain", b.Action+" "+orMain(db)+" "+scope)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"db": res.DB, "action": b.Action, "results": res.Results, "steps": res.Steps})
}

func orMain(db string) string {
	if db == "" {
		return "main"
	}
	return db
}

// dbPrivileges: GET /sites/{id}/db/privileges (read only)
func (s *Server) dbPrivileges(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.DBTools(site.Domain, sites.DBToolOp{Op: "privileges"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if res.Matrix == nil {
		res.Matrix = &sites.DBPrivMatrix{DBs: []sites.DBPrivDB{}, Users: []sites.DBPrivUser{}}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, res.Matrix)
}

// dbDump: GET /sites/{id}/db/dump/download?db= streams a gzip SQL dump. It holds password hashes and customer data, so it is
// limited to a signed-in browser session (not API tokens; the viewer role is excluded by the "/download" suffix rule).
func (s *Server) dbDump(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	db, ok := dbSelOf(w, r, r.URL.Query().Get("db"))
	if !ok {
		return
	}
	rc, size, err := s.prov.DBDumpOpen(site.Domain, db)
	if err != nil {
		s.audit(r, "db.dump.failed", site.Domain+" "+orMain(db))
		writeErr(w, 400, "döküm alınamadı: "+err.Error())
		return
	}
	defer rc.Close()
	s.audit(r, "db.dump.download", site.Domain+" "+orMain(db))
	name := site.Domain + "-" + orMain(db) + "-" + time.Now().UTC().Format("20060102-150405") + ".sql.gz"
	h := w.Header()
	h.Set("Content-Type", "application/gzip")
	h.Set("Content-Length", fmt.Sprint(size))
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) // the server's write timeout is for small replies
	n, err := io.Copy(w, rc)
	if err != nil || n != size { // never let a short copy pass as a complete dump
		log.Printf("db dökümü %s %s: %d/%d bayt: %v", site.Domain, orMain(db), n, size, err)
		panic(http.ErrAbortHandler)
	}
}

// ---- yükleme ----

type sqlUpload struct {
	Name string `json:"name"` // as the user named it
	Size int64  `json:"size"`
}

func stagedPrefix(site *store.Site) string { return sites.StagedSQLName(site.ID, "") }

// dbUploadList: GET /sites/{id}/db/uploads lists the dumps waiting for this site.
func (s *Server) dbUploadList(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	ents, _ := os.ReadDir(s.importDir())
	out := []sqlUpload{}
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, stagedPrefix(site)) || !sites.ValidSQLStaged(n) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			out = append(out, sqlUpload{Name: strings.TrimPrefix(n, stagedPrefix(site)), Size: info.Size()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, 200, map[string]any{"files": out, "max_bytes": sites.MaxSQLUpload})
}

// dbUploadPut: PUT /sites/{id}/db/uploads/{name} streams the body to disk as sql-<site id>-<name> (never into memory).
func (s *Server) dbUploadPut(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	name := r.PathValue("name")
	if !sites.ValidSQLUploadName(name) {
		writeErr(w, 400, "dosya adı .sql ya da .sql.gz ile bitmeli (yalnızca harf, rakam, nokta, tire, alt çizgi)")
		return
	}
	if !s.dbWritable(w, site) {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Hour))
	if err := os.MkdirAll(s.importDir(), 0o700); err != nil {
		writeErr(w, 500, "klasör oluşturulamadı")
		return
	}
	tmp, err := os.CreateTemp(s.importDir(), ".upload-*")
	if err != nil {
		writeErr(w, 500, "dosya yazılamadı")
		return
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, http.MaxBytesReader(w, r.Body, sites.MaxSQLUpload))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil || n == 0 {
		writeErr(w, 400, "yükleme tamamlanamadı")
		return
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.importDir(), sites.StagedSQLName(site.ID, name))); err != nil {
		writeErr(w, 500, "dosya kaydedilemedi")
		return
	}
	s.audit(r, "db.upload", site.Domain+" "+name)
	writeJSON(w, 200, sqlUpload{Name: name, Size: n})
}

// dbUploadDelete: DELETE /sites/{id}/db/uploads/{name}
func (s *Server) dbUploadDelete(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	name := r.PathValue("name")
	if !sites.ValidSQLUploadName(name) {
		writeErr(w, 400, "geçersiz dosya adı")
		return
	}
	_ = os.Remove(filepath.Join(s.importDir(), sites.StagedSQLName(site.ID, name)))
	s.audit(r, "db.upload.delete", site.Domain+" "+name)
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

// dbImport: POST /sites/{id}/db/import {db, file, wipe, confirm_domain}. It overwrites data, so the domain must be typed back
// (always, not only with wipe: a dump replaces rows with the same keys). The agent takes a backup first.
func (s *Server) dbImport(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		DB            string `json:"db"`
		File          string `json:"file"`
		Wipe          bool   `json:"wipe"`
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	db, ok := dbSelOf(w, r, b.DB)
	if !ok {
		return
	}
	if !sites.ValidSQLUploadName(b.File) {
		writeErr(w, 400, "geçersiz döküm dosyası adı (.sql ya da .sql.gz)")
		return
	}
	if !s.dbWritable(w, site) {
		return
	}
	staged := sites.StagedSQLName(site.ID, b.File)
	if _, err := os.Stat(filepath.Join(s.importDir(), staged)); err != nil {
		writeErr(w, 400, "dosya bulunamadı; önce yükleyin")
		return
	}
	what := "dökümü yüklemek veritabanındaki aynı anahtarlı satırların üzerine yazar"
	if b.Wipe {
		what = "dökümü yüklemeden önce veritabanındaki TÜM tablolar silinir"
	}
	if !needConfirm(w, site, b.ConfirmDomain, what) {
		return
	}
	op := sites.DBToolOp{Op: "import", DB: db, File: staged, Wipe: b.Wipe}
	if err := sites.ValidateDBToolOp(op); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// a multi-GB dump takes a long while; the server's 10 minute write limit is for ordinary replies
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3*time.Hour + 20*time.Minute))
	mode := "birleştir"
	if b.Wipe {
		mode = "önce sil"
	}
	res, ok := s.dbToolsRun(w, r, site, op, "db.import", orMain(db)+" "+b.File+" ("+mode+")")
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"db": res.DB, "steps": res.Steps})
}

// ---- uzaktan erişim izin listesi ----

// dbRemoteGet: GET /sites/{id}/db/remote
func (s *Server) dbRemoteGet(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.DBTools(site.Domain, sites.DBToolOp{Op: "remote_list"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if res.Remote == nil {
		res.Remote = &sites.DBRemoteInfo{Entries: []sites.DBRemoteEntry{}, Max: sites.MaxRemoteEntries}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, res.Remote)
}

// dbRemoteAdd: POST /sites/{id}/db/remote {db, address}. Creates a MariaDB account that may connect from that one address and
// returns its password once (browser session only: never through a token, never stored, never audited).
func (s *Server) dbRemoteAdd(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		DB      string `json:"db"`
		Address string `json:"address"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	db, ok := dbSelOf(w, r, b.DB)
	if !ok {
		return
	}
	ra, err := sites.NormRemoteAddr(b.Address)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.dbWritable(w, site) {
		return
	}
	s.createMu.Lock() // the entry limit check and the create must not race
	defer s.createMu.Unlock()
	res, ok := s.dbToolsRun(w, r, site, sites.DBToolOp{Op: "remote_add", DB: db, Address: ra.Display}, "db.remote.add", orMain(db)+" "+ra.Display)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"db": res.DB, "user": res.DB, "password": res.Password, "address": ra.Display, "remote": res.Remote, "steps": res.Steps})
}

// dbRemoteDel: DELETE /sites/{id}/db/remote?db=&address=&confirm= (confirm = the address typed back)
func (s *Server) dbRemoteDel(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	q := r.URL.Query()
	db, ok := dbSelOf(w, r, q.Get("db"))
	if !ok {
		return
	}
	addr := strings.TrimSpace(q.Get("address"))
	if addr == "" || len(addr) > 255 {
		writeErr(w, 400, "adres gerekli")
		return
	}
	if strings.TrimSpace(q.Get("confirm")) != addr {
		writeErr(w, 400, "silmeyi onaylamak için adresi tam yazın (confirm)")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, ok := s.dbToolsRun(w, r, site, sites.DBToolOp{Op: "remote_del", DB: db, Address: addr}, "db.remote.delete", orMain(db)+" "+clip(addr, 64))
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"remote": res.Remote, "steps": res.Steps})
}

// ---- sunucu geneli anahtar (yalnız yönetici) ----

// dbRemoteServerGet: GET /system/db-remote
func (s *Server) dbRemoteServerGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.prov.DBRemote(sites.DBRemoteOp{Op: "get"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

// dbRemoteServerPut: PUT /system/db-remote {enabled, drop_entries, confirm:"mariadb"}. Either direction restarts MariaDB (a few
// seconds in which every site's database is unreachable), so it needs the word typed back. Default state: off.
func (s *Server) dbRemoteServerPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled     bool   `json:"enabled"`
		DropEntries bool   `json:"drop_entries"`
		Confirm     string `json:"confirm"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if strings.TrimSpace(b.Confirm) != "mariadb" {
		writeErr(w, 400, "MariaDB yeniden başlatılacak (birkaç saniye tüm sitelerin veritabanı erişilemez olur): confirm alanına mariadb yazın")
		return
	}
	op := sites.DBRemoteOp{Op: "disable", DropEntries: b.DropEntries}
	action := "server.db-remote.disable"
	if b.Enabled {
		op = sites.DBRemoteOp{Op: "enable"}
		action = "server.db-remote.enable"
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	st, err := s.prov.DBRemote(op)
	if err != nil {
		s.audit(r, action+".failed", "")
		writeJSON(w, 400, map[string]any{"error": err.Error(), "status": st})
		return
	}
	s.audit(r, action, fmt.Sprintf("drop_entries=%v", b.DropEntries))
	writeJSON(w, 200, st)
}
