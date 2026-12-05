package agent

import (
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func TestAppRunArgsLoopbackOnlyAndLimited(t *testing.T) {
	for _, a := range sites.AppCatalog() {
		args := strings.Join(appRunArgs("x-abc123", a, 20001), " ")
		for _, want := range []string{"-p 127.0.0.1:20001:", "--security-opt no-new-privileges", "--memory 512m", "--restart unless-stopped", " " + a.Image} {
			if !strings.Contains(args, want) {
				t.Errorf("%s: eksik %q", a.Slug, want)
			}
		}
		if strings.Contains(args, "--privileged") || strings.Contains(args, "docker.sock") {
			t.Errorf("%s: ayrıcalıklı", a.Slug)
		}
	}
}

func TestAppCatalogSane(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range sites.AppCatalog() {
		if seen[a.Slug] || a.Port < 1 || !strings.HasPrefix(a.Volume, "/") || a.Image == "" {
			t.Errorf("hatalı kayıt: %+v", a)
		}
		seen[a.Slug] = true
		if !sites.ValidAppID(appID(a.Slug, "a.example.com")) {
			t.Errorf("kimlik geçersiz: %s", a.Slug)
		}
	}
}

func TestAppVhost(t *testing.T) {
	v := appVhost("n8n-abc123", "flow.example.com", 20005)
	if !strings.Contains(v, "flow.example.com {") || !strings.Contains(v, "reverse_proxy 127.0.0.1:20005") {
		t.Fatal(v)
	}
}

func TestAppsRejectBadInput(t *testing.T) {
	l := &Linux{H: &fakeHost{}}
	for _, op := range []sites.AppOp{
		{Op: "install", App: "nope", Domain: "a.example.com"},
		{Op: "install", App: "n8n", Domain: "bad domain;rm"},
		{Op: "remove", ID: "../../etc"},
		{Op: "stop", ID: "n8n-abc123"}, // valid shape but not installed
		{Op: "wat"},
	} {
		if _, err := l.Apps(op); err == nil {
			t.Errorf("%+v kabul edilmemeliydi", op)
		}
	}
}
