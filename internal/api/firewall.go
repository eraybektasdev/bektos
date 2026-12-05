package api

import (
	"net"
	"net/http"
	"strconv"

	"github.com/bektos/bektos/internal/sites"
)

// PanelPort returns the TCP port of a panel listening on a non-loopback address (0 otherwise).
// Strict firewall mode always keeps it open so the admin cannot cut their own access.
func PanelPort(addr string) int {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	if ip := net.ParseIP(h); h == "localhost" || (ip != nil && ip.IsLoopback()) {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

func (s *Server) fwDo(w http.ResponseWriter, r *http.Request, op sites.FirewallOp, audit string) {
	op.PanelPort, op.ClientIP = s.PanelPort, s.clientIP(r)
	res, err := s.prov.Firewall(op)
	if err != nil {
		if audit != "" {
			s.st.Audit(userOf(r).Username, audit+".failed", op.Op)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.st.Audit(userOf(r).Username, audit, op.Op+" "+op.IP+" "+op.Jail)
	}
	writeJSON(w, 200, res)
}

func (s *Server) fwStatus(w http.ResponseWriter, r *http.Request) {
	s.fwDo(w, r, sites.FirewallOp{Op: "status"}, "")
}

func (s *Server) fwApply(w http.ResponseWriter, r *http.Request) {
	var c sites.FirewallConfig
	if err := decode(r, &c); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.fwDo(w, r, sites.FirewallOp{Op: "apply", Config: &c}, "firewall.apply")
}

func (s *Server) fwConfirm(w http.ResponseWriter, r *http.Request) {
	s.fwDo(w, r, sites.FirewallOp{Op: "confirm"}, "firewall.confirm")
}

func (s *Server) fwCancel(w http.ResponseWriter, r *http.Request) {
	s.fwDo(w, r, sites.FirewallOp{Op: "cancel"}, "firewall.cancel")
}

func (s *Server) fwJail(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Jail   string `json:"jail"`
		IP     string `json:"ip"`
		Action string `json:"action"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.fwDo(w, r, sites.FirewallOp{Op: "jail", Jail: b.Jail, IP: b.IP, Action: b.Action}, "firewall.jail."+b.Action)
}

func (s *Server) fwWPLogin(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	a := "firewall.wplogin.off"
	if b.Enabled {
		a = "firewall.wplogin.on"
	}
	s.fwDo(w, r, sites.FirewallOp{Op: "wplogin", Enabled: b.Enabled}, a)
}
