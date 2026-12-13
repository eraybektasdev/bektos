package api

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestOpenAPIListsEveryRoute(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	rr := do(t, h, "GET", "/api/v1/openapi.json", "", nil)
	if rr.Code != 200 {
		t.Fatalf("giriş olmadan okunabilmeli: %d", rr.Code)
	}
	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &doc); err != nil || doc.OpenAPI == "" {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"/api/v1/sites", "/api/v1/sites/{id}/backups", "/api/v1/firewall", "/api/v1/mail/boxes", "/api/v1/users/{uid}", "/api/v1/openapi.json", "/api/v1/sites/{id}/db/extra", "/api/v1/sites/{id}/db/extra/{name}", "/api/v1/sites/{id}/ssl/retry", "/api/v1/notifications", "/api/v1/notifications/read", "/api/v1/notify/email", "/api/v1/notify/prefs"} {
		if doc.Paths[want] == nil {
			t.Errorf("%s şemada yok", want)
		}
	}
	if _, ok := doc.Paths["/api/v1/sites/{id}/backups"]["post"]; !ok {
		t.Error("POST backups yok")
	}
	n := 0
	for _, ops := range doc.Paths {
		n += len(ops)
	}
	if n < 90 {
		t.Errorf("çok az işlem: %d", n)
	}
	if !strings.Contains(LLMsText, "openapi.json") {
		t.Fatal("llms.txt şemaya işaret etmeli")
	}
}
