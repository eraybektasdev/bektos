package api

import (
	"net/http"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// Sunucu geneli PHP sürüm yöneticisi (yalnız yönetici). Kurma/kaldırma arka planda sürer: istek işi başlatıp 202 döner,
// ilerleme GET /system/php/status ile izlenir. Sürüm yalnızca izinli listeden (sites.PHPInstallable) olabilir; serbest paket adı yok.

// phpSysGet: GET /system/php — kurulu ve kurulabilir sürümler, depo durumu, boş disk, son iş.
func (s *Server) phpSysGet(w http.ResponseWriter, r *http.Request) {
	res, err := s.prov.PHPInstall(sites.PHPInstallOp{Op: "list"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, res)
}

// phpSysStatus: GET /system/php/status — yalnız son/çalışan iş (yoklama için hafif).
func (s *Server) phpSysStatus(w http.ResponseWriter, r *http.Request) {
	res, err := s.prov.PHPInstall(sites.PHPInstallOp{Op: "status"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"job": res.Job})
}

type phpSysReq struct {
	Version string `json:"version"`
	Confirm string `json:"confirm"`
}

// phpSysAction: POST /system/php/install | /remove {version, confirm:"php8.4"}. confirm sürümün adı olarak geri yazılır.
func (s *Server) phpSysAction(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var b phpSysReq
		if err := decode(r, &b); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
		if _, err := sites.ValidatePHPInstallVersion(b.Version); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if strings.TrimSpace(b.Confirm) != "php"+b.Version {
			what := "kurulacak (paketler indirilir, birkaç dakika sürer)"
			if op == "remove" {
				what = "kaldırılacak (PHP paketleri silinir)"
			}
			writeErr(w, 400, "PHP "+b.Version+" "+what+": onaylamak için confirm alanına php"+b.Version+" yazın")
			return
		}
		res, err := s.prov.PHPInstall(sites.PHPInstallOp{Op: op, Version: b.Version})
		if err != nil {
			s.audit(r, "php."+op+".failed", "php"+b.Version)
			writeErr(w, 400, err.Error())
			return
		}
		s.audit(r, "php."+op, "php"+b.Version)
		writeJSON(w, 202, res)
	}
}

// phpSysRepo: POST /system/php/repo {confirm:"ondrej"} — üçüncü taraf Ondřej Surý deposunu (ppa:ondrej/php) ekler.
// Bir güven kararı olduğundan yalnız tarayıcı oturumuyla yapılır (MCP/token yok) ve kelime geri yazılır.
func (s *Server) phpSysRepo(w http.ResponseWriter, r *http.Request) {
	var b phpSysReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if strings.TrimSpace(b.Confirm) != "ondrej" {
		writeErr(w, 400, "üçüncü taraf bir apt deposu (ppa:ondrej/php, Ondřej Surý) eklenecek ve sunucudaki PHP paketleri bu depodan gelecek: onaylamak için confirm alanına ondrej yazın")
		return
	}
	res, err := s.prov.PHPInstall(sites.PHPInstallOp{Op: "repo_add"})
	if err != nil {
		s.audit(r, "php.repo.failed", "ppa:ondrej/php")
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "php.repo", "ppa:ondrej/php")
	writeJSON(w, 202, res)
}
