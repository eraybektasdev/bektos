package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

const zid = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fakeCF(t *testing.T) (*httptest.Server, *[]string) {
	var mu sync.Mutex
	var log []string
	recs := []map[string]any{{"id": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "type": "A", "name": "example.com", "content": "1.1.1.1", "ttl": 1, "proxied": true}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, r.Method+" "+r.URL.Path)
		ok := func(v any) { json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(403)
			json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]string{{"Message": "Invalid token"}}})
			return
		}
		switch {
		case r.URL.Path == "/user/tokens/verify":
			ok(map[string]string{"status": "active"})
		case r.URL.Path == "/zones":
			ok([]map[string]string{{"id": zid, "name": "example.com"}})
		case strings.HasSuffix(r.URL.Path, "/dns_records") && r.Method == "GET":
			ok(recs)
		case strings.HasSuffix(r.URL.Path, "/dns_records") && r.Method == "POST":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			b["id"] = "cccccccccccccccccccccccccccccccc"
			recs = append(recs, b)
			ok(b)
		case r.Method == "PUT":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			ok(b)
		case r.Method == "DELETE":
			ok(map[string]string{"id": "x"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &log
}

func TestDNS(t *testing.T) {
	cf, calls := fakeCF(t)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, sites.DryRun{})
	srv.cfBase = cf.URL
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	if rr := do(t, h, "PUT", "/api/v1/dns", `{"token":"bad"}`, ck); rr.Code != 400 {
		t.Fatalf("yanlış anahtar reddedilmeli: %d", rr.Code)
	}
	if v, _ := st.GetSetting(dnsTokenKey); v != "" {
		t.Fatal("kaydedilmemeliydi")
	}
	if rr := do(t, h, "POST", "/api/v1/dns/point", `{"domain":"example.com"}`, ck); rr.Code != 400 {
		t.Fatalf("bağlı değilken reddedilmeli: %d", rr.Code)
	}
	rr := do(t, h, "PUT", "/api/v1/dns", `{"token":"good","server_ip":"203.0.113.5"}`, ck)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "good") {
		t.Fatalf("anahtar geri döndürülmemeli: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "PUT", "/api/v1/dns", `{"server_ip":"abc"}`, ck); rr.Code != 400 {
		t.Fatal("geçersiz IP reddedilmeli")
	}
	if rr := do(t, h, "GET", "/api/v1/dns/zones", "", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), "example.com") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "GET", "/api/v1/dns/zones/../records", "", ck); rr.Code == 200 {
		t.Fatal("geçersiz bölge")
	}
	if rr := do(t, h, "GET", "/api/v1/dns/zones/zz/records", "", ck); rr.Code != 502 {
		t.Fatalf("geçersiz bölge kimliği Cloudflare'e gitmemeli: %d", rr.Code)
	}
	for _, bad := range []string{`{"type":"SOA","name":"a","content":"b","ttl":1}`, `{"type":"A","name":"a\nb","content":"1.2.3.4","ttl":1}`, `{"type":"MX","name":"a","content":"m.x","ttl":1}`, `{"type":"TXT","name":"a","content":"v","ttl":5}`} {
		if rr := do(t, h, "POST", "/api/v1/dns/zones/"+zid+"/records", bad, ck); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if rr := do(t, h, "POST", "/api/v1/dns/zones/"+zid+"/records", `{"type":"TXT","name":"_x.example.com","content":"v=1","ttl":300}`, ck); rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// point: root record exists but is proxied → updated; www missing → created
	rr = do(t, h, "POST", "/api/v1/dns/point", `{"domain":"example.com"}`, ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "güncellendi") || !strings.Contains(rr.Body.String(), "eklendi") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/dns/point", `{"domain":"other.org"}`, ck); rr.Code != 404 {
		t.Fatalf("başka hesabın alan adı: %d", rr.Code)
	}
	// agents (tokens) may read but not change
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"a","scope":"full"}`, ck).Body.String()
	i := strings.Index(tk, `"token":"`)
	token := tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	for _, m := range [][2]string{{"DELETE", "/api/v1/dns"}, {"POST", "/api/v1/dns/point"}, {"DELETE", "/api/v1/dns/zones/" + zid + "/records/" + zid}} {
		req := httptest.NewRequest(m[0], m[1], strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 403 && w.Code != 401 {
			t.Errorf("%v token ile yapılabildi: %d", m, w.Code)
		}
	}
	_ = calls
}
