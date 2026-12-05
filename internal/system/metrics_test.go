package system

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const stat1 = "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3\n"
const stat2 = "cpu  200 0 200 1100 100 0 0 0 0 0\n"

func TestCPUTimes(t *testing.T) {
	b, tot, err := cpuTimes(stat1)
	if err != nil || b != 200 || tot != 1000 {
		t.Fatalf("%d %d %v", b, tot, err)
	}
	if _, _, err := cpuTimes("garbage"); err == nil {
		t.Fatal("hata beklenirdi")
	}
	if _, _, err := cpuTimes("cpu  1 2 x 4 5"); err == nil {
		t.Fatal("sayı olmayan alan")
	}
}

func TestMemInfo(t *testing.T) {
	u, tot, err := memInfo("MemTotal:        4000000 kB\nMemFree: 100 kB\nMemAvailable:    3000000 kB\n")
	if err != nil || tot != 4000000*1024 || u != 1000000*1024 {
		t.Fatalf("%d %d %v", u, tot, err)
	}
	if _, _, err := memInfo("MemTotal: 5 kB\n"); err == nil {
		t.Fatal("MemAvailable yoksa hata")
	}
	if _, _, err := memInfo("MemTotal: 5 kB\nMemAvailable: 9 kB\n"); err == nil {
		t.Fatal("kullanılabilir toplamdan büyük olamaz")
	}
}

func TestSamplerDeltas(t *testing.T) {
	dir := t.TempDir()
	w := func(name, c string) { os.WriteFile(filepath.Join(dir, name), []byte(c), 0o644) }
	w("meminfo", "MemTotal: 1000 kB\nMemAvailable: 250 kB\n")
	w("loadavg", "1.50 0.8 0.4 1/200 999\n")
	w("stat", stat1)
	s := &Sampler{Proc: dir, DiskPath: dir}
	a, err := s.Read(time.Unix(1000, 0))
	if err != nil || a.CPU != 0 || a.MemUsed != 750*1024 || a.Load1 != 1.5 || a.DiskTotal == 0 {
		t.Fatalf("%+v %v", a, err)
	}
	w("stat", stat2) // +200 busy of +600 total
	b, _ := s.Read(time.Unix(1060, 0))
	if b.CPU < 33.2 || b.CPU > 33.4 {
		t.Fatalf("cpu = %v", b.CPU)
	}
	if _, err := (&Sampler{Proc: filepath.Join(dir, "yok")}).Read(time.Now()); err == nil {
		t.Fatal("/proc yoksa hata (macOS)")
	}
}

func TestAlerts(t *testing.T) {
	if a := Alerts(Sample{DiskUsed: 50, DiskTotal: 100, MemUsed: 50, MemTotal: 100}); len(a) != 0 {
		t.Fatalf("%+v", a)
	}
	a := Alerts(Sample{DiskUsed: 90, DiskTotal: 100, MemUsed: 95, MemTotal: 100})
	if len(a) != 2 || a[0].Level != "warn" || a[1].Kind != "memory" {
		t.Fatalf("%+v", a)
	}
	if a := Alerts(Sample{DiskUsed: 96, DiskTotal: 100}); len(a) != 1 || a[0].Level != "crit" {
		t.Fatalf("%+v", a)
	}
	if a := Alerts(Sample{}); len(a) != 0 {
		t.Fatal("boş örnek uyarı üretmemeli")
	}
}

func TestDownsample(t *testing.T) {
	var in []Sample
	for i := 0; i < 1000; i++ {
		in = append(in, Sample{TS: int64(i), CPU: float64(i % 2 * 100), MemTotal: 10})
	}
	out := Downsample(in, 100)
	if len(out) != 100 || out[99].TS != 999 || out[0].CPU != 50 {
		t.Fatalf("%d %+v", len(out), out[0])
	}
	if got := Downsample(in[:10], 100); len(got) != 10 {
		t.Fatal("kısa liste olduğu gibi kalmalı")
	}
}
