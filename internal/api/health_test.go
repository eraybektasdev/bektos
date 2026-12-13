package api

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type pingProv struct {
	sites.DryRun
	err   error
	calls int
}

func (p *pingProv) Ping() error { p.calls++; return p.err }

// Denetim KURU-SAG-3: /health ajanı denetlemiyordu. Ajan yanıt vermezse status "degraded", agent_ok=false olur; HTTP
// durumu 200 kalır (update.sh `curl -fsS` ile yalnız HTTP başarısına bakar, yalancı geri dönüş tetiklenmemeli).
func TestHealthReportsAgentState(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	p := &pingProv{}
	srv := New(st, p)
	h := srv.Handler()

	get := func() (int, map[string]any, string) {
		r := do(t, h, "GET", "/api/v1/health", "", nil)
		var m map[string]any
		_ = json.Unmarshal(r.Body.Bytes(), &m)
		return r.Code, m, r.Body.String()
	}
	if code, m, _ := get(); code != 200 || m["status"] != "ok" || m["agent_ok"] != true {
		t.Fatalf("sağlıklı: %d %v", code, m)
	}
	// önbellek: TTL içinde yeniden ajana bağlanılmaz
	get()
	get()
	if p.calls != 1 {
		t.Errorf("ajan her istekte yoklanmamalı: %d çağrı", p.calls)
	}

	p.err = errors.New("panel-agent'a bağlanılamadı: dial unix /run/bektos/agent.sock: connect: no such file")
	srv.healthAt = time.Time{} // önbelleği düşür
	code, m, body := get()
	if code != 200 {
		t.Fatalf("ajan yokken de HTTP 200 olmalı (update.sh geri dönüşü): %d", code)
	}
	if m["status"] != "degraded" || m["agent_ok"] != false {
		t.Fatalf("ajan yokken degraded beklenir: %v", m)
	}
	if strings.Contains(body, "agent.sock") || strings.Contains(body, "dial") {
		t.Errorf("kimliksiz uç hata metnini sızdırmamalı: %s", body)
	}

	p.err = nil
	srv.healthAt = time.Time{}
	if _, m, _ := get(); m["status"] != "ok" || m["agent_ok"] != true {
		t.Fatalf("ajan dönünce ok: %v", m)
	}
}

// Ajan bağlı olmayan (kuru çalışma) kurulumda alan hiç yok, durum ok.
func TestHealthDryRunHasNoAgentField(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	r := do(t, h, "GET", "/api/v1/health", "", nil)
	var m map[string]any
	_ = json.Unmarshal(r.Body.Bytes(), &m)
	if r.Code != 200 || m["status"] != "ok" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if _, has := m["agent_ok"]; has {
		t.Errorf("ajan yokken agent_ok olmamalı: %v", m)
	}
}
