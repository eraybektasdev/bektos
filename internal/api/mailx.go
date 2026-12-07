package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

// E-posta genişletmeleri (bkz. docs/eposta-yonetimi.md): kota ve kullanım, yönlendirme, otomatik yanıt, oluşturulan parola.
// Hepsi tek tipli ajan işlemi (sites.MailOp) olarak gider; doğrulama sites/mail.go ve ajandadadır. Değiştiren uçlar yalnızca
// tarayıcı oturumuyla yapılır (yönlendirme gelen postayı dışarı taşıyabilir, sıfırlama parola üretir); okuma uçları token'a açıktır.

// mailUsage: GET /mail/usage — kutu başına disk kullanımı (du; kutu çoksa birkaç saniye sürebilir, bu yüzden /mail'den ayrı).
func (s *Server) mailUsage(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "usage"}, "")
}

type mailLocalReq struct {
	Domain string `json:"domain"`
	Local  string `json:"local"`
}

func (s *Server) mailBoxQuota(w http.ResponseWriter, r *http.Request) {
	var b struct {
		mailLocalReq
		QuotaMB int `json:"quota_mb"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.mailDo(w, r, sites.MailOp{Op: "box_quota", Domain: b.Domain, Local: b.Local, QuotaMB: b.QuotaMB}, "mail.box.quota")
}

// mailBoxReset: POST /mail/boxes/reset — rastgele yeni parola üretir ve yanıtta BİR KEZ döndürür (günlüğe/denetime yazılmaz).
func (s *Server) mailBoxReset(w http.ResponseWriter, r *http.Request) {
	var b mailLocalReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.mailDo(w, r, sites.MailOp{Op: "box_reset", Domain: b.Domain, Local: b.Local}, "mail.box.reset")
}

func (s *Server) mailFwdSet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		mailLocalReq
		Dests    []string `json:"dests"`
		KeepCopy bool     `json:"keep_copy"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.mailDo(w, r, sites.MailOp{Op: "fwd_set", Domain: b.Domain, Local: b.Local, Dests: b.Dests, KeepCopy: b.KeepCopy}, "mail.forward.set")
}

func (s *Server) mailFwdDel(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "fwd_del", Domain: r.PathValue("domain"), Local: r.PathValue("local")}, "mail.forward.delete")
}

func (s *Server) mailAutoSet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		mailLocalReq
		Subject string `json:"subject"`
		Body    string `json:"body"`
		Until   string `json:"until"`
		Days    int    `json:"days"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.mailDo(w, r, sites.MailOp{Op: "auto_set", Domain: b.Domain, Local: b.Local, Subject: b.Subject, Body: b.Body, Until: b.Until, Days: b.Days}, "mail.auto.set")
}

func (s *Server) mailAutoDel(w http.ResponseWriter, r *http.Request) {
	s.mailDo(w, r, sites.MailOp{Op: "auto_del", Domain: r.PathValue("domain"), Local: r.PathValue("local")}, "mail.auto.delete")
}
