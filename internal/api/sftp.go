package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) sftpDo(w http.ResponseWriter, r *http.Request, op sites.SFTPOp, audit string) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	// Askıdaki sitede erişim açan işlemler (aç, parola sıfırla, anahtar ekle) reddedilir; kapatmak ve durum okumak serbest.
	switch op.Op {
	case "enable", "reset_password", "set_key":
		if site.Status == "suspended" {
			writeErr(w, 400, "site askıda; önce geri açın")
			return
		}
	}
	res, err := s.prov.SFTP(site.Domain, op)
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", site.Domain)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.audit(r, audit, site.Domain) // never the password or key
	}
	writeJSON(w, 200, res)
}

func (s *Server) sftpStatus(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "status"}, "")
}
func (s *Server) sftpEnable(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "enable"}, "sftp.enable")
}
func (s *Server) sftpDisable(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "disable"}, "sftp.disable")
}
func (s *Server) sftpReset(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "reset_password"}, "sftp.reset")
}
func (s *Server) sftpClearKey(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "clear_key"}, "sftp.key.clear")
}
func (s *Server) sftpSetKey(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Key string `json:"key"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.sftpDo(w, r, sites.SFTPOp{Op: "set_key", Key: b.Key}, "sftp.key.set")
}
func (s *Server) sftpChrootOn(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "chroot_on"}, "sftp.chroot.on")
}
func (s *Server) sftpChrootOff(w http.ResponseWriter, r *http.Request) {
	s.sftpDo(w, r, sites.SFTPOp{Op: "chroot_off"}, "sftp.chroot.off")
}
