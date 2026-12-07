package api

import (
	"encoding/json"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// The file manager works on a site's web root (WordPress, static) or the current release (Node/Next apps); see
// agent.Files for the safety model.

func (s *Server) fileOp(w http.ResponseWriter, r *http.Request, op sites.FileOp, audit string) (sites.FileResult, bool) {
	site := s.siteOfKinds(w, r, "dosya yöneticisi bu site türünde kullanılamaz", "wordpress", "static", "nextjs", "node")
	if site == nil {
		return sites.FileResult{}, false
	}
	return s.fileOpOn(w, r, site, op, audit)
}

func (s *Server) fileOpOn(w http.ResponseWriter, r *http.Request, site *store.Site, op sites.FileOp, audit string) (sites.FileResult, bool) {
	res, err := s.prov.Files(site.Domain, op)
	if err != nil {
		writeErr(w, 400, err.Error())
		return res, false
	}
	if audit != "" {
		d := op.Path
		if len(op.Paths) > 0 {
			d = clip(strings.Join(op.Paths, ", "), 300)
		}
		if op.ID != "" {
			d += " " + op.ID
		}
		if op.To != "" {
			d += " → " + op.To
		}
		s.audit(r, audit, site.Domain+" "+clip(d, 500))
	}
	return res, true
}

func (s *Server) filesList(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" {
		p = "/"
	}
	res, ok := s.fileOp(w, r, sites.FileOp{Op: "list", Path: p}, "")
	if !ok {
		return
	}
	if res.Entries == nil {
		res.Entries = []sites.FileEntry{}
	}
	writeJSON(w, 200, map[string]any{"path": path.Clean("/" + p), "entries": res.Entries})
}

// filesDownload serves a file as an opaque attachment: it can never be rendered as a page.
func (s *Server) filesDownload(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	res, ok := s.fileOp(w, r, sites.FileOp{Op: "read", Path: p}, "")
	if !ok {
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+urlEscape(path.Base(p)))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Length", strconv.Itoa(len(res.Data)))
	_, _ = w.Write(res.Data)
}

type fileWriteReq struct {
	Path string `json:"path"`
	Data []byte `json:"data"` // base64 in JSON
}

func (s *Server) filesWrite(w http.ResponseWriter, r *http.Request) {
	var b fileWriteReq
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		writeErr(w, 400, "geçersiz istek (dosya en fazla 5 MB)")
		return
	}
	if _, ok := s.fileOp(w, r, sites.FileOp{Op: "write", Path: b.Path, Data: b.Data}, "files.write"); ok {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	}
}

type fileMoveReq struct {
	Path string `json:"path"`
	To   string `json:"to"`
}

func (s *Server) filesMkdir(w http.ResponseWriter, r *http.Request) {
	var b fileMoveReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, ok := s.fileOp(w, r, sites.FileOp{Op: "mkdir", Path: b.Path}, "files.mkdir"); ok {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	}
}

func (s *Server) filesRename(w http.ResponseWriter, r *http.Request) {
	var b fileMoveReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, ok := s.fileOp(w, r, sites.FileOp{Op: "rename", Path: b.Path, To: b.To}, "files.rename"); ok {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	}
}

// filesDelete moves the item to the site's trash (recoverable for 30 days). permanent=1 deletes it for good.
func (s *Server) filesDelete(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if r.URL.Query().Get("permanent") == "1" {
		if _, ok := s.fileOp(w, r, sites.FileOp{Op: "delete", Path: p}, "files.delete"); ok {
			writeJSON(w, 200, map[string]string{"status": "deleted"})
		}
		return
	}
	if res, ok := s.fileOp(w, r, sites.FileOp{Op: "trash", Path: p}, "files.trash"); ok {
		writeJSON(w, 200, map[string]string{"status": "trashed", "id": res.Note})
	}
}

func (s *Server) filesChmod(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Path      string `json:"path"`
		Mode      string `json:"mode"`
		DirMode   string `json:"dir_mode"`
		Recursive bool   `json:"recursive"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, err := sites.ValidateChmod(b.Mode, false); err != nil { // early refusal of 777, special bits, junk; the agent checks again by type
		writeErr(w, 400, err.Error())
		return
	}
	if b.Recursive {
		if _, err := sites.ValidateChmod(b.DirMode, true); err != nil {
			writeErr(w, 400, "klasör izni: "+err.Error())
			return
		}
	}
	if _, ok := s.fileOp(w, r, sites.FileOp{Op: "chmod", Path: b.Path, Mode: b.Mode, DirMode: b.DirMode, Recursive: b.Recursive}, "files.chmod"); ok {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	}
}

func (s *Server) filesZip(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Paths []string `json:"paths"`
		To    string   `json:"to"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if len(b.Paths) == 0 || len(b.Paths) > sites.MaxZipPaths {
		writeErr(w, 400, "sıkıştırılacak öğe sayısı 1-"+strconv.Itoa(sites.MaxZipPaths)+" olmalı")
		return
	}
	if !strings.HasSuffix(strings.ToLower(b.To), ".zip") {
		writeErr(w, 400, "arşiv adı .zip ile bitmeli")
		return
	}
	if res, ok := s.fileOp(w, r, sites.FileOp{Op: "zip", Paths: b.Paths, To: b.To}, "files.zip"); ok {
		writeJSON(w, 200, map[string]any{"status": "ok", "count": res.Count})
	}
}

func (s *Server) filesUnzip(w http.ResponseWriter, r *http.Request) {
	site := s.siteOfKinds(w, r, "dosya yöneticisi bu site türünde kullanılamaz", "wordpress", "static", "nextjs", "node")
	if site == nil {
		return
	}
	var b struct {
		Path          string `json:"path"`
		To            string `json:"to"`
		Overwrite     bool   `json:"overwrite"`
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.Overwrite && !needConfirm(w, site, b.ConfirmDomain, "var olan dosyaların üzerine yazılacak") {
		return
	}
	if res, ok := s.fileOpOn(w, r, site, sites.FileOp{Op: "unzip", Path: b.Path, To: b.To, Overwrite: b.Overwrite}, "files.unzip"); ok {
		writeJSON(w, 200, map[string]any{"status": "ok", "count": res.Count})
	}
}

func (s *Server) filesTrashList(w http.ResponseWriter, r *http.Request) {
	res, ok := s.fileOp(w, r, sites.FileOp{Op: "trash_list"}, "")
	if !ok {
		return
	}
	if res.Trash == nil {
		res.Trash = []sites.TrashEntry{}
	}
	writeJSON(w, 200, map[string]any{"items": res.Trash, "keep_days": sites.TrashKeepDays, "max": sites.MaxTrashEntries})
}

func (s *Server) filesTrashRestore(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID string `json:"id"`
		To string `json:"to"`
	}
	if err := decode(r, &b); err != nil || !sites.ValidTrashID(b.ID) {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if res, ok := s.fileOp(w, r, sites.FileOp{Op: "trash_restore", ID: b.ID, To: b.To}, "files.trash.restore"); ok {
		writeJSON(w, 200, map[string]string{"status": "restored", "path": res.Note})
	}
}

// filesTrashDelete removes one trash item (id) or empties the trash; both are permanent and need confirm_domain.
func (s *Server) filesTrashDelete(w http.ResponseWriter, r *http.Request) {
	site := s.siteOfKinds(w, r, "dosya yöneticisi bu site türünde kullanılamaz", "wordpress", "static", "nextjs", "node")
	if site == nil {
		return
	}
	id := r.URL.Query().Get("id")
	op, audit, what := sites.FileOp{Op: "trash_empty"}, "files.trash.empty", "çöp kutusu kalıcı olarak boşaltılacak"
	if id != "" {
		if !sites.ValidTrashID(id) {
			writeErr(w, 400, "geçersiz çöp kutusu kimliği")
			return
		}
		op, audit, what = sites.FileOp{Op: "trash_purge", ID: id}, "files.trash.purge", "öğe kalıcı olarak silinecek"
	}
	if !needConfirm(w, site, r.URL.Query().Get("confirm_domain"), what) {
		return
	}
	if _, ok := s.fileOpOn(w, r, site, op, audit); ok {
		writeJSON(w, 200, map[string]string{"status": "deleted"})
	}
}

func urlEscape(s string) string {
	const hex = "0123456789ABCDEF"
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' {
			b = append(b, c)
		} else {
			b = append(b, '%', hex[c>>4], hex[c&15])
		}
	}
	return string(b)
}
