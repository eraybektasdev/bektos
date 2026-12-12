package api

import (
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/system"
)

const (
	metricEvery = time.Minute
	metricKeep  = 7 * 24 * time.Hour
	usageTTL    = 5 * time.Minute
)

type monitorState struct {
	mu      sync.Mutex // guards the fields below; never held across a slow call
	usageMu sync.Mutex // one du/ps pass over all sites at a time (held across Usage(), mu is not)
	usage   []sites.SiteUsage
	usageAt time.Time
	alerted map[string]string // kind -> level already written to the audit log
	sampler *system.Sampler
}

// StartMetrics samples the host once a minute and keeps a week of history in the database.
func (s *Server) StartMetrics() {
	s.mon.sampler = system.NewSampler()
	go func() {
		t := time.NewTicker(metricEvery)
		defer t.Stop()
		for {
			s.sampleOnce(time.Now())
			<-t.C
		}
	}()
}

func (s *Server) sampleOnce(now time.Time) {
	m, err := s.mon.sampler.Read(now)
	if err != nil { // not Linux, or /proc hidden: monitoring simply stays empty
		return
	}
	if err := s.st.AddMetric(m, metricKeep); err != nil {
		log.Printf("ölçüm kaydedilemedi: %v", err)
		return
	}
	// write an audit line when a condition appears, not every minute while it lasts
	s.mon.mu.Lock()
	defer s.mon.mu.Unlock()
	if s.mon.alerted == nil {
		s.mon.alerted = map[string]string{}
	}
	now2 := map[string]string{}
	for _, a := range system.Alerts(m) {
		now2[a.Kind] = a.Level
		if s.mon.alerted[a.Kind] != a.Level {
			s.st.Audit("izleme", "alert."+a.Kind+"."+a.Level, a.Message)
			kind, title := "disk_full", "Disk dolu"
			if a.Kind == "memory" {
				kind, title = "memory_high", "Bellek yüksek"
			}
			s.emit(Event{Kind: kind, Level: a.Level, Title: title, Body: a.Message})
		}
	}
	s.mon.alerted = now2
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours < 1 || hours > 168 {
		hours = 24
	}
	list, err := s.st.Metrics(time.Now().Add(-time.Duration(hours) * time.Hour).Unix())
	if err != nil {
		writeErr(w, 500, "ölçümler okunamadı")
		return
	}
	resp := map[string]any{"hours": hours, "samples": system.Downsample(list, 240), "alerts": []system.Alert{}}
	if n := len(list); n > 0 {
		resp["latest"] = list[n-1]
		if a := system.Alerts(list[n-1]); a != nil {
			resp["alerts"] = a
		}
	}
	writeJSON(w, 200, resp)
}

// siteUsage runs `du` and `ps` for every site, so the answer is cached for a few minutes. The slow Usage() call runs
// under usageMu only: mon.mu (which the minute sampler needs) is held just to read or store the cache, so a long
// du cannot delay the sampler, its alerts or the metric history.
func (s *Server) siteUsage(w http.ResponseWriter, r *http.Request) {
	fresh := r.URL.Query().Get("fresh") != ""
	cached := func() bool {
		s.mon.mu.Lock()
		defer s.mon.mu.Unlock()
		if !fresh && s.mon.usage != nil && time.Since(s.mon.usageAt) < usageTTL {
			writeJSON(w, 200, map[string]any{"sites": s.mon.usage, "at": s.mon.usageAt.Unix()})
			return true
		}
		return false
	}
	if cached() {
		return
	}
	s.mon.usageMu.Lock()
	defer s.mon.usageMu.Unlock()
	if cached() { // another request filled the cache while this one waited
		return
	}
	u, err := s.prov.Usage()
	if err != nil {
		writeErr(w, 500, "kullanım okunamadı: "+err.Error())
		return
	}
	if u == nil {
		u = []sites.SiteUsage{}
	}
	now := time.Now()
	s.mon.mu.Lock()
	s.mon.usage, s.mon.usageAt = u, now
	s.mon.mu.Unlock()
	writeJSON(w, 200, map[string]any{"sites": u, "at": now.Unix()})
}
