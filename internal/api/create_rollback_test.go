package api

import (
	"strings"
	"testing"
)

// Kurulum sunucuda tamamlandıktan sonra panel kaydı yazılamazsa (UNIQUE dışı hata: kilit, disk dolu...) site sunucuda
// sahipsiz kalmamalı; yönetici dalında da bayi dalındaki gibi Deprovision çağrılır.
func TestAdminSiteCreateRollsBackWhenRecordFails(t *testing.T) {
	prov := newBlockProv()
	e := newRSEnv(t, prov)
	done := make(chan []byte, 1)
	codes := make(chan int, 1)
	go func() {
		rr := do(t, e.h, "POST", "/api/v1/sites", `{"domain":"yarim.example.com","kind":"static"}`, e.admin)
		codes <- rr.Code
		done <- rr.Body.Bytes()
	}()
	<-prov.started
	if err := e.st.Close(); err != nil { // kayıt yazımı başarısız olsun
		t.Fatal(err)
	}
	close(prov.release)
	if c, b := <-codes, <-done; c != 500 || !strings.Contains(string(b), "geri alındı") {
		t.Fatalf("yarım kurulum: %d %s", c, b)
	}
	if !prov.wasRemoved("yarim.example.com") {
		t.Fatal("kurulum sunucudan geri alınmalı (Deprovision)")
	}
}
