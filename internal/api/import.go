package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

const (
	defaultImportDir = "/var/lib/bektos/incoming"
	maxImportBytes   = 8 << 30
)

func (s *Server) importDir() string {
	if s.ImportDir != "" {
		return s.ImportDir
	}
	return defaultImportDir
}

type importFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (s *Server) importList(w http.ResponseWriter, r *http.Request) {
	ents, _ := os.ReadDir(s.importDir())
	out := []importFile{}
	for _, e := range ents {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && sites.ValidImportName(e.Name()) {
			out = append(out, importFile{e.Name(), info.Size()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, 200, out)
}

// importUpload streams the request body to disk (archives are far too big for the JSON path).
func (s *Server) importUpload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !sites.ValidImportName(name) {
		writeErr(w, 400, "dosya adı .tar.gz, .tgz, .tar, .tar.zst, .tar.bz2, .tar.xz veya .zip ile bitmeli (yalnızca harf, rakam, nokta, tire, alt çizgi)")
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
	n, err := io.Copy(tmp, http.MaxBytesReader(w, r.Body, maxImportBytes))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil || n == 0 {
		writeErr(w, 400, "yükleme tamamlanamadı")
		return
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.importDir(), name)); err != nil {
		writeErr(w, 500, "dosya kaydedilemedi")
		return
	}
	s.st.Audit(userOf(r).Username, "import.upload", name)
	writeJSON(w, 200, importFile{name, n})
}

func (s *Server) importDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !sites.ValidImportName(name) {
		writeErr(w, 400, "geçersiz dosya adı")
		return
	}
	_ = os.Remove(filepath.Join(s.importDir(), name))
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

type importReq struct {
	File       string `json:"file"`
	Domain     string `json:"domain"`
	AdminEmail string `json:"admin_email"`
}

// importSite creates a fresh WordPress site, then replaces its content with the archive. If the import
// fails the new site is removed again, so a failed attempt leaves nothing behind.
func (s *Server) importSite(w http.ResponseWriter, r *http.Request) {
	var req importReq
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	domain, err := sites.ValidateDomain(req.Domain)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !sites.ValidImportName(req.File) {
		writeErr(w, 400, "geçersiz dosya adı")
		return
	}
	if err := sites.ValidateEmail(req.AdminEmail); err != nil {
		writeErr(w, 400, "geçerli bir yönetici e-postası gerekli")
		return
	}
	if _, err := os.Stat(filepath.Join(s.importDir(), req.File)); err != nil {
		writeErr(w, 400, "dosya bulunamadı; önce yükleyin")
		return
	}
	if existing, _ := s.st.ListSites(); existing != nil {
		for _, e := range existing {
			if e.Domain == domain {
				writeErr(w, 409, "bu alan adı zaten ekli")
				return
			}
		}
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	pres, err := s.prov.Provision(sites.Request{Domain: domain, Kind: "wordpress", AdminEmail: strings.TrimSpace(req.AdminEmail)})
	if err != nil {
		writeErr(w, 500, "kurulum başarısız: "+err.Error())
		return
	}
	ires, err := s.prov.Import(domain, sites.ImportOp{File: req.File})
	if err != nil {
		_ = s.prov.Deprovision(domain)
		s.st.Audit(userOf(r).Username, "site.import.failed", domain)
		writeErr(w, 400, "içe aktarma başarısız, yeni site geri alındı: "+err.Error())
		return
	}
	site, err := s.st.CreateSite(domain, "wordpress", "active", 0, "", "")
	if err != nil {
		writeErr(w, 500, "site kaydedilemedi")
		return
	}
	_ = os.Remove(filepath.Join(s.importDir(), req.File))
	s.st.Audit(userOf(r).Username, "site.import", domain)
	writeJSON(w, 201, map[string]any{"site": site, "steps": append(pres.Steps, ires.Steps...), "credentials": pres.Credentials})
}
