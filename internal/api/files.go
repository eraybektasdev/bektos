package api

import (
	"encoding/json"
	"net/http"
	"path"
	"strconv"

	"github.com/bektos/bektos/internal/sites"
)

// The file manager works on a WordPress site's web root only (see agent.Files for the safety model).

func (s *Server) fileOp(w http.ResponseWriter, r *http.Request, op sites.FileOp, audit string) (sites.FileResult, bool) {
	site := s.siteOfKinds(w, r, "dosya yöneticisi yalnızca WordPress ve statik siteler için", "wordpress", "static")
	if site == nil {
		return sites.FileResult{}, false
	}
	res, err := s.prov.Files(site.Domain, op)
	if err != nil {
		writeErr(w, 400, err.Error())
		return res, false
	}
	if audit != "" {
		d := op.Path
		if op.To != "" {
			d += " → " + op.To
		}
		s.st.Audit(userOf(r).Username, audit, site.Domain+" "+d)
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

func (s *Server) filesDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.fileOp(w, r, sites.FileOp{Op: "delete", Path: r.URL.Query().Get("path")}, "files.delete"); ok {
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
