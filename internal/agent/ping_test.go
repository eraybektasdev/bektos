package agent

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func pingSock(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "bp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return filepath.Join(d, "a.sock")
}

// Gerçek handle() ile: ajan ping'e hemen ve sağlayıcıya (kilitlere) dokunmadan yanıt verir.
func TestAgentPingAnswers(t *testing.T) {
	sock := pingSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix soket açılamadı:", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handle(c, panicProv{}) // sağlayıcının her yöntemi paniğe düşer: ping ona hiç ulaşmamalı
		}
	}()
	if err := (Client{Socket: sock}).Ping(); err != nil {
		t.Fatalf("canlı ajan ping'e yanıt vermeli: %v", err)
	}
}

func TestAgentPingFailures(t *testing.T) {
	old := pingTimeout
	pingTimeout = 300 * time.Millisecond
	defer func() { pingTimeout = old }()

	// soket yok
	if err := (Client{Socket: filepath.Join(os.TempDir(), "yok-bektos.sock")}).Ping(); err == nil {
		t.Error("soket yokken hata beklenir")
	}

	// bağlanıp hiç yanıt vermeyen (takılı) ajan
	sock := pingSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix soket açılamadı:", err)
	}
	var mu sync.Mutex
	var held []net.Conn
	defer func() {
		ln.Close()
		mu.Lock()
		for _, c := range held {
			c.Close()
		}
		mu.Unlock()
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	start := time.Now()
	if err := (Client{Socket: sock}).Ping(); err == nil {
		t.Error("yanıt vermeyen ajan için hata beklenir")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("ping zaman aşımına uğramadı: %v", d)
	}
}

// Eski bir ajan "ping"i tanımaz ama yanıt verir: canlı sayılır (güncelleme sırasında yalancı "degraded" olmasın).
func TestAgentPingOldAgentCountsAsAlive(t *testing.T) {
	sock := pingSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix soket açılamadı:", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var req map[string]any
				_ = json.NewDecoder(c).Decode(&req)
				_ = json.NewEncoder(c).Encode(Response{Error: "bilinmeyen işlem"})
			}()
		}
	}()
	if err := (Client{Socket: sock}).Ping(); err != nil {
		t.Fatalf("yanıt veren eski ajan canlı sayılmalı: %v", err)
	}
}
