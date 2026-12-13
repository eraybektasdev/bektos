package agent

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// panicProv: Provision paniğe düşer; diğer işlemler (gömülü arayüz) çağrılmaz.
type panicProv struct{ sites.Provisioner }

func (panicProv) Provision(sites.Request) (sites.Result, error) { panic("deneme paniği") }

// Denetim AGEN-SAG-8: bir işlemdeki panik tüm root ajanı öldürmemeli; yalnız o istek hata yanıtı almalı.
// Düzeltme olmadan panik `go handle` gorutininde yakalanmaz ve test sürecinin tamamı çöker.
func TestHandleRecoversFromPanic(t *testing.T) {
	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() { handle(srv, panicProv{}); close(done) }()
	_ = cli.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(cli).Encode(Request{Op: "provision", Site: sites.Request{Domain: "ornek.com"}}); err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := json.NewDecoder(cli).Decode(&resp); err != nil {
		t.Fatalf("panik sonrası hata yanıtı okunamadı: %v", err)
	}
	if resp.OK || !strings.Contains(resp.Error, "beklenmeyen hata") {
		t.Fatalf("hata yanıtı beklenir: %+v", resp)
	}
	if strings.Contains(resp.Error, "deneme paniği") {
		t.Errorf("panik ayrıntısı panele sızmamalı (günlükte kalır): %q", resp.Error)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handle panikten sonra dönmedi")
	}
}

func TestRecoverHandlerNoPanicWritesNothing(t *testing.T) {
	srv, cli := net.Pipe()
	defer cli.Close()
	defer srv.Close()
	recoverHandler(srv, nil) // panik yoksa yazma yok (yazsaydı Pipe'ta bloklanırdı ve süre dolardı)
}
