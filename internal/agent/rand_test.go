package agent

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

// failReader: rastgele kaynağı bozuk gösterir.
type failReader struct{}

func (failReader) Read([]byte) (int, error) { return 0, errors.New("entropi kaynağı yok") }

// breakRand rastgele kaynağını testin sonuna kadar bozar.
func breakRand(t *testing.T) {
	t.Helper()
	old := randSource
	randSource = failReader{}
	t.Cleanup(func() { randSource = old })
}

// Denetim AGEN-SAG-8 kalıntısı: randHex/randPassword rastgele kaynak hata verince panik atıyordu; ajan işleyicileri ve
// kilit tutan arka plan işleri bu yüzden yarım işle düşüyordu. Artık hata döner. Düzeltme olmadan bu testler panikle düşer.
func TestRandHelpersReturnErrorInsteadOfPanic(t *testing.T) {
	breakRand(t)
	if s, err := randHex(8); err == nil || s != "" {
		t.Errorf("randHex hata dönmeli: %q %v", s, err)
	}
	if s, err := randPassword(20); err == nil || s != "" {
		t.Errorf("randPassword hata dönmeli: %q %v", s, err)
	}
	if _, err := newJobID(); err == nil {
		t.Error("newJobID hata dönmeli")
	}
}

func TestRandHelpersNormalOutput(t *testing.T) {
	a, err := randHex(16)
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(a) {
		t.Fatalf("randHex: %q %v", a, err)
	}
	b, _ := randHex(16)
	if a == b {
		t.Error("iki çağrı aynı değeri verdi")
	}
	p, err := randPassword(24)
	if err != nil || !regexp.MustCompile(`^[abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789]{24}$`).MatchString(p) {
		t.Fatalf("randPassword: %q %v", p, err)
	}
}

// Yüksek riskli çağrı yerleri: kimlik bilgisi üreten akışlar hiçbir sistem komutu çalıştırmadan hata döner.
func TestCredentialFlowsFailCleanlyWithoutRandomness(t *testing.T) {
	breakRand(t)

	h := newFake()
	l := &Linux{H: h}
	if _, err := l.Provision(sites.Request{Domain: "ornek.com", Kind: "wordpress", AdminEmail: "a@ornek.com"}); err == nil {
		t.Fatal("WordPress kurulumu hata dönmeli")
	}
	if h.has("useradd") || h.has("mysql") {
		t.Errorf("rastgelelik yokken sistem değiştirildi: %v", h.cmds)
	}

	xl, xh := newXDBHost("ornek.com")
	if _, err := xl.ExtraDB("ornek.com", sites.ExtraDBOp{Op: "create", Name: "shop"}); err == nil {
		t.Fatal("ek veritabanı oluşturma hata dönmeli")
	}
	if strings.Contains(xAllSQL(xh), "CREATE USER") {
		t.Error("parolasız/zayıf parolalı kullanıcı oluşturulmamalı")
	}
}

// Kaynak taraması: ajan ve totp paketinde panic() çağrısı kalmamalı (yeni yardımcılar da hata dönmeli).
func TestNoPanicCallsInAgentSources(t *testing.T) {
	re := regexp.MustCompile(`(^|[^\w.])panic\(`)
	for _, dir := range []string{".", "../totp"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(src), "\n") {
				code := line
				if j := strings.Index(code, "//"); j >= 0 {
					code = code[:j]
				}
				if re.MatchString(code) {
					t.Errorf("%s:%d: panic() çağrısı; hata döndürün: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}
