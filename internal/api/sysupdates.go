package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) updDo(w http.ResponseWriter, r *http.Request, op, audit string) {
	res, err := s.prov.SysUpdates(sites.UpdOp{Op: op})
	if err != nil {
		if audit != "" {
			s.st.Audit(userOf(r).Username, audit+".failed", "")
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.st.Audit(userOf(r).Username, audit, "")
	}
	writeJSON(w, 200, res)
}

func (s *Server) updList(w http.ResponseWriter, r *http.Request)  { s.updDo(w, r, "list", "") }
func (s *Server) updCheck(w http.ResponseWriter, r *http.Request) { s.updDo(w, r, "check", "") }
func (s *Server) updApply(w http.ResponseWriter, r *http.Request) {
	s.updDo(w, r, "apply", "sysupdates.apply")
}

func (s *Server) sslList(w http.ResponseWriter, r *http.Request) {
	c, err := s.prov.SSL()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if c == nil {
		c = []sites.CertInfo{}
	}
	writeJSON(w, 200, c)
}
