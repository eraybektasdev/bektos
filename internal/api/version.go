package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Panel sürümü ve "yeni sürüm var" bildirimi. Panel günde bir kez GitHub'ın herkese açık "en son sürüm" uç noktasını okur
// (kimlik, alan adı ya da sürüm bilgisi göndermez; yalnızca genel bir User-Agent). -update-check=false ile kapatılır.
// Panel kendini GÜNCELLEMEZ: yalnızca bildirir; güncelleme docs/update.md'deki gibi sunucuda yapılır.

// DefaultVersionURL: en son (taslak ve ön sürüm olmayan) sürüm.
const DefaultVersionURL = "https://api.github.com/repos/eraybektasdev/bektos/releases/latest"

type versionState struct {
	Latest    string // etiket, örn. "v0.1.2"
	URL       string // sürüm sayfası (yalnızca https://github.com/ ile başlar)
	CheckedAt time.Time
	Err       string
}

// parseSemver "v1.2.3" ya da "1.2.3" biçimini ayrıştırır; ön sürüm/derleme ekleri ("-rc1", "+x") ve "dev" reddedilir.
func parseSemver(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" || p[0] == '+' || p[0] == '-' {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// newerVersion: latest, current'tan KESİN yeniyse true. İkisinden biri ayrıştırılamazsa false (dev derlemesi bildirim almaz).
func newerVersion(current, latest string) bool {
	c, ok1 := parseSemver(current)
	l, ok2 := parseSemver(latest)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// checkVersionNow en son sürümü bir kez okur ve sonucu önbelleğe yazar.
func (s *Server) checkVersionNow() {
	url := s.VersionURL
	if url == "" {
		url = DefaultVersionURL
	}
	st := versionState{CheckedAt: time.Now().UTC()}
	tag, page, err := fetchLatestRelease(url)
	if err != nil {
		st.Err = err.Error()
	} else {
		st.Latest, st.URL = tag, page
	}
	s.verMu.Lock()
	if err != nil && s.verState.Latest != "" { // önceki başarılı sonucu geçici bir hata silmesin
		st.Latest, st.URL = s.verState.Latest, s.verState.URL
	}
	s.verState = st
	s.verMu.Unlock()
}

func fetchLatestRelease(url string) (tag, page string, err error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "bektos-panel")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return "", "", fmt.Errorf("sürüm bilgisi alınamadı")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("sürüm bilgisi alınamadı (HTTP %d)", resp.StatusCode)
	}
	var rel struct {
		Tag        string `json:"tag_name"`
		HTML       string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", "", fmt.Errorf("sürüm bilgisi okunamadı")
	}
	if rel.Draft || rel.Prerelease {
		return "", "", fmt.Errorf("en son sürüm kararlı değil")
	}
	if _, ok := parseSemver(rel.Tag); !ok {
		return "", "", fmt.Errorf("sürüm etiketi anlaşılmadı")
	}
	// bağlantı arayüzde tıklanabilir olacak: yalnızca GitHub sayfası kabul edilir
	if !strings.HasPrefix(rel.HTML, "https://github.com/") {
		rel.HTML = ""
	}
	return rel.Tag, rel.HTML, nil
}

// StartVersionCheck: açılıştan bir dakika sonra, sonra her interval'de (hata olursa saatte bir) en son sürümü sorar.
func (s *Server) StartVersionCheck(interval time.Duration) {
	go func() {
		time.Sleep(time.Minute)
		for {
			s.checkVersionNow()
			s.verMu.Lock()
			failed := s.verState.Err != ""
			s.verMu.Unlock()
			if failed {
				time.Sleep(time.Hour)
			} else {
				time.Sleep(interval)
			}
		}
	}()
}

// GET /api/v1/version — her oturum açmış rol okuyabilir.
func (s *Server) versionInfo(w http.ResponseWriter, r *http.Request) {
	s.verMu.Lock()
	st := s.verState
	s.verMu.Unlock()
	out := map[string]any{
		"version":          s.Version,
		"check_enabled":    s.UpdateCheck,
		"latest":           st.Latest,
		"release_url":      st.URL,
		"update_available": s.UpdateCheck && newerVersion(s.Version, st.Latest),
		"error":            st.Err,
	}
	if !st.CheckedAt.IsZero() {
		out["checked_at"] = st.CheckedAt.Format(time.RFC3339)
	}
	writeJSON(w, 200, out)
}
