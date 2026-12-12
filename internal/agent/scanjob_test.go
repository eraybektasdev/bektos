package agent

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
)

// slowScanHost makes the first grep of a scan take as long as the test wants (a big site: hours), like the real
// OSHost.Run it ends early when its context ends (the job ceiling). All other commands go to the sec fake under a lock,
// because the scan runs in the job goroutine while the test goroutine asks for its status.
type slowScanHost struct {
	*secHost
	mu      sync.Mutex
	started chan struct{}
	release chan struct{}
	once    sync.Once
	panicOn bool
}

func newSlowScan() (*Linux, *slowScanHost) {
	_, h := newSec()
	s := &slowScanHost{secHost: h, started: make(chan struct{}), release: make(chan struct{})}
	return &Linux{H: s}, s
}

func (s *slowScanHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if err := ctx.Err(); err != nil { // exec.CommandContext on a finished context never starts the command
		return "", err
	}
	if name == "grep" {
		s.once.Do(func() { close(s.started) })
		if s.panicOn {
			panic("grep patladı")
		}
		select {
		case <-s.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.secHost.Run(ctx, stdin, name, args...)
}

func (s *slowScanHost) WriteFile(p string, d []byte, m os.FileMode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.secHost.WriteFile(p, d, m)
}

func (s *slowScanHost) Remove(p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.secHost.Remove(p)
}

func waitCh(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s beklenirken zaman aşımı", what)
	}
}

// scan_start uzun süren taramayı arka planda başlatır. Bağlantı kapandıktan sonra da
// scan_status ile işin durumu ve sonucu alınabilir.
func TestScanJobStartStatusResult(t *testing.T) {
	l, h := newSlowScan()
	h.grep["eval[[:space:]]*"] = "/srv/sites/ornek.com/public/wp-content/themes/t/x.php:12:<?php eval(base64_decode('AAAA'));\n"
	t0 := time.Now()
	res, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan_start"})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(t0) > 2*time.Second {
		t.Fatalf("scan_start taramayı beklemeden dönmeli: %v", time.Since(t0))
	}
	if res.Job == nil || res.Job.State != "running" || res.Job.Domain != "ornek.com" {
		t.Fatalf("çalışan iş beklenir: %+v", res.Job)
	}
	waitCh(t, h.started, "grep")

	// çalışırken: durum "running", sonuç alanları boş (yarım sonuç temiz sanılmasın), adım görünür
	st, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan_status"})
	if err != nil || st.Job == nil || st.Job.State != "running" || !strings.HasPrefix(st.Job.Step, "imza taraması 1/") {
		t.Fatalf("running + adım beklenir: %v %+v", err, st.Job)
	}
	if st.Findings == nil || len(st.Findings) != 0 || st.Clam != "skipped" {
		t.Fatalf("çalışırken sonuç alanları boş/varsayılan olmalı: %+v", st)
	}
	// genel kilit serbest, tarama kilidi dolu
	if !l.mu.TryLock() {
		t.Fatal("tarama l.mu'yu tutmamalı")
	}
	l.mu.Unlock()

	// aynı site: çalışan işe bağlanır (yeniden deneme kaybettirmez); başka site: reddedilir
	again, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan_start"})
	if err != nil || again.Job == nil || !again.Job.Started.Equal(res.Job.Started) {
		t.Fatalf("aynı site için ikinci başlatma çalışan işe bağlanmalı: %v %+v", err, again.Job)
	}
	if _, err = l.Security("baska.com", sites.SecurityOp{Op: "scan_start"}); err == nil || !strings.Contains(err.Error(), "ornek.com") {
		t.Fatalf("başka sitenin taraması sürerken reddedilmeli ve hangi sitenin tarandığını söylemeli: %v", err)
	}
	if _, err = l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); err == nil {
		t.Fatal("iş sürerken senkron tarama da reddedilmeli (tek tarama)")
	}

	close(h.release)
	l.scanj.wait()
	st, err = l.Security("ornek.com", sites.SecurityOp{Op: "scan_status"})
	if err != nil || st.Job == nil || st.Job.State != "done" || st.Job.Finished == nil {
		t.Fatalf("done beklenir: %v %+v", err, st.Job)
	}
	if len(st.Findings) == 0 || st.Findings[0].Rule != "eval-kodlu" || st.Incomplete {
		t.Fatalf("sonuç okunabilmeli: %+v", st)
	}
	// sonuç bir kez okunmakla silinmez (panel yeniden bağlanıp tekrar okuyabilir)
	if st2, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan_status"}); len(st2.Findings) != len(st.Findings) {
		t.Fatal("sonuç ikinci okumada kaybolmamalı")
	}
	// iş bitince kilit serbest: yeni tarama başlar (eski sonucun üstüne yazar)
	if !l.scanMu.TryLock() {
		t.Fatal("iş bitince scanMu serbest kalmalı")
	}
	l.scanMu.Unlock()
	next, err := l.Security("baska.com", sites.SecurityOp{Op: "scan_start"})
	if err != nil || next.Job.State != "running" {
		t.Fatalf("bitince başka site taranabilmeli: %v", err)
	}
	l.scanj.wait()
}

func TestScanStatusUnknownSite(t *testing.T) {
	l, _ := newSlowScan()
	st, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan_status"})
	if err != nil || st.Job == nil || st.Job.State != "none" {
		t.Fatalf("kayıt yoksa state=none beklenir (ajan yeniden başlamış olabilir): %v %+v", err, st.Job)
	}
	if _, err = l.Security("../etc", sites.SecurityOp{Op: "scan_status"}); err == nil {
		t.Fatal("geçersiz alan adı reddedilmeli")
	}
	if _, err = l.Security("../etc", sites.SecurityOp{Op: "scan_start"}); err == nil {
		t.Fatal("geçersiz alan adı reddedilmeli")
	}
}

// Taramanın tek bir üst sınırı var; dolunca bekleyen komutlar kesilir ve sonuç "eksik" olur, "temiz" değil.
func TestScanJobCeilingMarksIncomplete(t *testing.T) {
	old := scanJobLimit
	scanJobLimit = 80 * time.Millisecond
	defer func() { scanJobLimit = old }()
	l, h := newSlowScan() // grep serbest bırakılmaz: yalnız bağlam sonu kurtarır
	if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan_start"}); err != nil {
		t.Fatal(err)
	}
	waitCh(t, h.started, "grep")
	l.scanj.wait()
	st, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan_status"})
	if st.Job.State != "done" || !st.Incomplete {
		t.Fatalf("üst sınır dolunca iş 'done' ve sonuç Incomplete olmalı: %+v %v", st.Job, st.Incomplete)
	}
	if len(st.Findings) != 0 {
		t.Fatal("bulgu uydurulmamalı")
	}
	if !l.scanMu.TryLock() {
		t.Fatal("scanMu serbest kalmalı")
	}
	l.scanMu.Unlock()
}

// Tarama işi paniklerse ajan ölmez, iş "failed" olur ve kilit açılır (yeniden denenebilir).
func TestScanJobPanicFails(t *testing.T) {
	l, h := newSlowScan()
	h.panicOn = true
	if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan_start"}); err != nil {
		t.Fatal(err)
	}
	l.scanj.wait()
	st, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan_status"})
	if st.Job.State != "failed" || !strings.Contains(st.Job.Error, "beklenmeyen hata") {
		t.Fatalf("failed beklenir: %+v", st.Job)
	}
	if !l.scanMu.TryLock() {
		t.Fatal("panikten sonra scanMu açık kalmamalı")
	}
	l.scanMu.Unlock()
}

func TestScanJobPrune(t *testing.T) {
	var j scanJobs
	j.m = map[string]*scanEntry{}
	now := time.Now().UTC()
	old := now.Add(-scanKeepFor - time.Minute)
	j.m["eski.com"] = &scanEntry{job: sites.ScanJob{State: "done", Finished: &old}}
	run := &scanEntry{job: sites.ScanJob{State: "running", Started: old}}
	j.m["calisan.com"] = run
	for i := 0; i < scanKeepMax+5; i++ {
		f := now.Add(-time.Duration(i) * time.Second)
		j.m[string(rune('a'+i%26))+string(rune('a'+i/26))+".com"] = &scanEntry{job: sites.ScanJob{State: "done", Finished: &f}}
	}
	j.pruneLocked(now)
	if _, ok := j.m["eski.com"]; ok {
		t.Error("bir günden eski sonuç silinmeli")
	}
	if j.m["calisan.com"] != run {
		t.Error("çalışan iş asla silinmemeli")
	}
	if len(j.m) > scanKeepMax+1 { // +1: çalışan iş sınıra sayılır ama silinmez
		t.Errorf("kayıt sayısı sınırlanmalı: %d", len(j.m))
	}
}

// Ajan soketi üzerinden: scan_start bağlantıyı tutmadan döner, sonuç AYRI bir bağlantıdan okunur; eşzamanlı "scan" soketten reddedilir.
func TestScanJobOverSocket(t *testing.T) {
	l, h := newSlowScan()
	call := func(op string) Response {
		t.Helper()
		srv, cli := net.Pipe()
		go handle(srv, l)
		_ = cli.SetDeadline(time.Now().Add(5 * time.Second))
		defer cli.Close()
		if err := json.NewEncoder(cli).Encode(Request{Op: "security", Domain: "ornek.com", Sec: &sites.SecurityOp{Op: op}}); err != nil {
			t.Fatal(err)
		}
		var resp Response
		if err := json.NewDecoder(cli).Decode(&resp); err != nil {
			t.Fatalf("%s: yanıt okunamadı: %v", op, err)
		}
		return resp
	}
	start := call("scan_start")
	if !start.OK || start.SecRes == nil || start.SecRes.Job == nil || start.SecRes.Job.State != "running" {
		t.Fatalf("scan_start: %+v", start)
	}
	waitCh(t, h.started, "grep")
	if r := call("scan"); r.OK || !strings.Contains(r.Error, "scan_start") {
		t.Fatalf("soketten senkron tarama reddedilmeli: %+v", r)
	}
	close(h.release)
	l.scanj.wait()
	st := call("scan_status")
	if !st.OK || st.SecRes.Job.State != "done" {
		t.Fatalf("scan_status: %+v", st)
	}
}
