package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/bektoswp"
	"github.com/bektos/bektos/internal/scan"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/vuln"
)

const keySetting = "wordfence_api_key"

func (s *Server) vulnStatus(w http.ResponseWriter, r *http.Request) {
	_, kerr := s.st.GetSetting(keySetting)
	out := map[string]any{"key_set": kerr == nil, "feed_url": s.FeedURL, "loaded": false}
	if idx := s.Vuln.Get(); idx != nil {
		out["loaded"], out["records"], out["updated_at"] = true, idx.Count, idx.At
	}
	s.updMu.Lock()
	out["updating"], out["progress"], out["error"] = s.updating, s.updMsg, s.updErr
	s.updMu.Unlock()
	writeJSON(w, 200, out)
}

func (s *Server) vulnSetKey(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Key string `json:"key"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	b.Key = strings.TrimSpace(b.Key)
	if b.Key == "" {
		_ = s.st.DeleteSetting(keySetting)
		s.audit(r, "vuln.key.remove", "")
		writeJSON(w, 200, map[string]string{"status": "removed"})
		return
	}
	if len(b.Key) < 16 || len(b.Key) > 512 || strings.ContainsAny(b.Key, " \r\n\t") {
		writeErr(w, 400, "geçersiz API anahtarı")
		return
	}
	if err := s.st.SetSetting(keySetting, b.Key); err != nil { // the key itself is never logged or returned
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.audit(r, "vuln.key.set", "")
	writeJSON(w, 200, map[string]string{"status": "saved"})
}

// vulnUpdate starts a background refresh of the vulnerability database.
// source "bektoswp" (default) needs no key; "wordfence" uses the saved API key.
func (s *Server) vulnUpdate(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Source string `json:"source"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &b); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
	}
	if b.Source == "" {
		b.Source = "bektoswp"
	}
	if b.Source != "bektoswp" && b.Source != "wordfence" {
		writeErr(w, 400, "kaynak bektoswp veya wordfence olmalı")
		return
	}
	if b.Source == "wordfence" {
		if _, err := s.st.GetSetting(keySetting); err != nil {
			writeErr(w, 400, "önce Wordfence API anahtarını girin")
			return
		}
	}
	if !s.startUpdate(b.Source) {
		writeErr(w, 409, "güncelleme zaten sürüyor")
		return
	}
	s.audit(r, "vuln.update.start", b.Source)
	writeJSON(w, 202, map[string]string{"status": "started"})
}

// startUpdate runs the refresh in the background; false if one is already running.
func (s *Server) startUpdate(source string) bool {
	s.updMu.Lock()
	if s.updating {
		s.updMu.Unlock()
		return false
	}
	s.updating, s.updMsg, s.updErr = true, "başlıyor…", ""
	s.updMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
		defer cancel()
		progress := func(m string) { s.updMu.Lock(); s.updMsg = m; s.updMu.Unlock() }
		err := s.refresh(ctx, source, progress)
		s.updMu.Lock()
		s.updating, s.updMsg = false, ""
		if err != nil {
			s.updErr = err.Error()
		} else {
			s.updAt = time.Now()
		}
		s.updMu.Unlock()
	}()
	return true
}

func (s *Server) refresh(ctx context.Context, source string, progress func(string)) error {
	switch source {
	case "wordfence":
		key, err := s.st.GetSetting(keySetting)
		if err != nil {
			return errors.New("API anahtarı yok")
		}
		idx, err := vuln.Download(s.FeedURL, key, s.FeedPath)
		if err != nil {
			return errors.New(strings.ReplaceAll(err.Error(), key, "***")) // never echo the key
		}
		s.Vuln.Set(idx)
		return nil
	default:
		build := s.BuildFeed
		if build == nil {
			build = func(ctx context.Context, progress func(string)) error {
				feed, err := bektoswp.Build(ctx, bektoswp.Options{NVDKey: os.Getenv("NVD_API_KEY"), Log: progress})
				if err != nil {
					return err
				}
				return feed.Write(s.FeedPath)
			}
		}
		if err := build(ctx, progress); err != nil {
			return err
		}
		idx, err := vuln.LoadFile(s.FeedPath)
		if err != nil {
			return err
		}
		s.Vuln.Set(idx)
		return nil
	}
}

// StartAutoUpdate refreshes the bektoswp database when it is missing or stale, then every interval.
func (s *Server) StartAutoUpdate(interval time.Duration) {
	go func() {
		time.Sleep(30 * time.Second)
		for {
			if st, err := os.Stat(s.FeedPath); err != nil || time.Since(st.ModTime()) > interval {
				s.startUpdate("bektoswp")
			}
			time.Sleep(time.Hour)
		}
	}()
}

func (s *Server) wpSite(w http.ResponseWriter, r *http.Request) *store.Site {
	return s.siteOfKinds(w, r, "bu işlem yalnızca WordPress siteleri için", "wordpress")
}

// siteOfKinds resolves {id} and checks the site is one of the given kinds.
func (s *Server) siteOfKinds(w http.ResponseWriter, r *http.Request, msg string, kinds ...string) *store.Site {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return nil
	}
	site, err := s.st.SiteByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "site bulunamadı")
		return nil
	} else if err != nil {
		writeErr(w, 500, "hata")
		return nil
	}
	for _, k := range kinds {
		if site.Kind == k {
			return site
		}
	}
	writeErr(w, 400, msg)
	return nil
}

func (s *Server) scanSite(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	info, err := s.prov.WPInfo(site.Domain)
	if err != nil {
		writeErr(w, 500, "tarama başarısız: "+err.Error())
		return
	}
	rep := scan.Build(site.Domain, info, s.Vuln.Get(), time.Now())
	b, _ := json.Marshal(rep)
	_ = s.st.SaveScan(site.ID, string(b))
	s.audit(r, "site.scan", site.Domain)
	s.notifyScan(site.Domain, rep)
	writeJSON(w, 200, rep)
}

func (s *Server) lastScan(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	b, err := s.st.LastScan(site.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "bu site henüz taranmadı")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(b))
}

// notifyScan: taramada orta ve üstü bulgu varsa "security_scan" olayı üretir. Aynı site ve aynı bulgu sayısı için 24 saatte bir.
func (s *Server) notifyScan(domain string, rep scan.Report) {
	var crit, med int
	for _, f := range rep.Findings {
		switch f.Severity {
		case "critical", "high":
			crit++
		case "medium":
			med++
		}
	}
	if crit+med == 0 {
		return
	}
	lvl := "warn"
	if crit > 0 {
		lvl = "crit"
	}
	s.emit(Event{Kind: "security_scan", Level: lvl, Site: domain,
		Title:  fmt.Sprintf("Güvenlik taraması: %s sitesinde %d bulgu", domain, crit+med),
		Body:   fmt.Sprintf("%d kritik/yüksek, %d orta önemde bulgu; güvenlik puanı %d/100. Siteler > Güvenlik'ten ayrıntıya bakın.", crit, med, rep.Score),
		Dedupe: fmt.Sprintf("scan:%s:%d:%d", domain, crit, med), DedupeFor: 24 * time.Hour})
}
