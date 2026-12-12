package api

import (
	"net/http"
	"time"
)

// healthTTL: ajan yoklamasının önbellek süresi. /health kimliksizdir; her istek ajana bağlanmasın.
const healthTTL = 5 * time.Second

// agentPinger: ajana bağlı sağlayıcı (agent.Client). Kuru çalışmada (ajan yok) bu arayüz yoktur.
type agentPinger interface{ Ping() error }

// agentAlive ajana ping atar; sonuç healthTTL süresince önbellekte tutulur. Ajan yoksa (kuru çalışma) ok=false, known=false.
func (s *Server) agentAlive() (alive, known bool) {
	p, ok := s.prov.(agentPinger)
	if !ok {
		return false, false
	}
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if !s.healthAt.IsZero() && time.Since(s.healthAt) < healthTTL {
		return s.healthOK, true
	}
	s.healthOK = p.Ping() == nil
	s.healthAt = time.Now()
	return s.healthOK, true
}

// health: panel ayakta mı (HTTP 200) ve root ajan yanıt veriyor mu (agent_ok). Ajan yanıt vermiyorsa status "degraded"
// olur AMA HTTP durumu yine 200'dür: install/update.sh yalnız HTTP başarısına bakıp başarısız sürümde eski sürüme döner;
// ajanın o an yeniden başlıyor olması bu geri dönüşü tetiklememeli. İzleme araçları agent_ok alanına bakmalıdır.
// Kimliksiz uçta hata metni verilmez.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"status": "ok"}
	if alive, known := s.agentAlive(); known {
		out["agent_ok"] = alive
		if !alive {
			out["status"] = "degraded"
		}
	}
	writeJSON(w, 200, out)
}
