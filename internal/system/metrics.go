package system

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Sample is one reading of the host's load. CPU is the share of time busy since the previous sample.
type Sample struct {
	TS        int64   `json:"ts"`
	CPU       float64 `json:"cpu"` // percent, 0-100
	Load1     float64 `json:"load1"`
	MemUsed   uint64  `json:"mem_used"`
	MemTotal  uint64  `json:"mem_total"`
	DiskUsed  uint64  `json:"disk_used"`
	DiskTotal uint64  `json:"disk_total"`
}

// cpuTimes returns (busy, total) jiffies from the first line of /proc/stat.
func cpuTimes(stat string) (busy, total uint64, err error) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0, fmt.Errorf("beklenmeyen /proc/stat")
	}
	var v []uint64
	for _, x := range f[1:] {
		n, e := strconv.ParseUint(x, 10, 64)
		if e != nil {
			return 0, 0, e
		}
		v = append(v, n)
	}
	for _, n := range v {
		total += n
	}
	idle := v[3]
	if len(v) > 4 {
		idle += v[4] // iowait counts as idle
	}
	return total - idle, total, nil
}

// memInfo returns used and total bytes. "Used" excludes reclaimable cache (MemAvailable), like `free`.
func memInfo(s string) (used, total uint64, err error) {
	var tot, avail uint64
	var gotT, gotA bool
	for _, line := range strings.Split(s, "\n") {
		k, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		n, e := strconv.ParseUint(f[0], 10, 64)
		if e != nil {
			continue
		}
		switch k {
		case "MemTotal":
			tot, gotT = n*1024, true
		case "MemAvailable":
			avail, gotA = n*1024, true
		}
	}
	if !gotT || !gotA || avail > tot {
		return 0, 0, fmt.Errorf("beklenmeyen /proc/meminfo")
	}
	return tot - avail, tot, nil
}

func loadAvg(s string) float64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseFloat(f[0], 64)
	return n
}

// Sampler reads host metrics from /proc (Linux). The first call has no previous CPU reading and reports 0.
type Sampler struct {
	Proc, DiskPath      string
	lastBusy, lastTotal uint64
	have                bool
}

func NewSampler() *Sampler { return &Sampler{Proc: "/proc", DiskPath: "/"} }

func (s *Sampler) Read(now time.Time) (Sample, error) {
	stat, err := os.ReadFile(s.Proc + "/stat")
	if err != nil {
		return Sample{}, err
	}
	mem, err := os.ReadFile(s.Proc + "/meminfo")
	if err != nil {
		return Sample{}, err
	}
	busy, total, err := cpuTimes(string(stat))
	if err != nil {
		return Sample{}, err
	}
	used, tot, err := memInfo(string(mem))
	if err != nil {
		return Sample{}, err
	}
	out := Sample{TS: now.Unix(), MemUsed: used, MemTotal: tot}
	if s.have && total > s.lastTotal {
		out.CPU = float64(busy-s.lastBusy) / float64(total-s.lastTotal) * 100
		if out.CPU > 100 {
			out.CPU = 100
		}
	}
	s.lastBusy, s.lastTotal, s.have = busy, total, true
	if la, e := os.ReadFile(s.Proc + "/loadavg"); e == nil {
		out.Load1 = loadAvg(string(la))
	}
	var fs syscall.Statfs_t
	if e := syscall.Statfs(s.DiskPath, &fs); e == nil {
		bs := uint64(fs.Bsize)
		out.DiskTotal = uint64(fs.Blocks) * bs
		out.DiskUsed = (uint64(fs.Blocks) - uint64(fs.Bfree)) * bs
	}
	return out, nil
}

// Alert is a condition the admin should look at.
type Alert struct {
	Kind    string `json:"kind"`  // disk | memory
	Level   string `json:"level"` // warn | crit
	Message string `json:"message"`
}

// Alerts judges the latest sample: disk >= 85% warns, >= 95% is critical; memory >= 92% warns.
func Alerts(s Sample) []Alert {
	var a []Alert
	if s.DiskTotal > 0 {
		p := float64(s.DiskUsed) / float64(s.DiskTotal) * 100
		switch {
		case p >= 95:
			a = append(a, Alert{"disk", "crit", fmt.Sprintf("Disk %%%.0f dolu: yedekler ve siteler yazamayabilir, yer açın.", p)})
		case p >= 85:
			a = append(a, Alert{"disk", "warn", fmt.Sprintf("Disk %%%.0f dolu: eski yedekleri silmeyi ya da diski büyütmeyi düşünün.", p)})
		}
	}
	if s.MemTotal > 0 {
		if p := float64(s.MemUsed) / float64(s.MemTotal) * 100; p >= 92 {
			a = append(a, Alert{"memory", "warn", fmt.Sprintf("Bellek %%%.0f dolu: sunucu yavaşlayabilir ya da süreçler öldürülebilir.", p)})
		}
	}
	return a
}

// Downsample keeps at most max points by averaging equal buckets (the chart does not need more).
func Downsample(in []Sample, max int) []Sample {
	if max < 1 || len(in) <= max {
		return in
	}
	out := make([]Sample, 0, max)
	for i := 0; i < max; i++ {
		lo, hi := i*len(in)/max, (i+1)*len(in)/max
		if hi <= lo {
			continue
		}
		var c, l float64
		var mu, du uint64
		for _, s := range in[lo:hi] {
			c += s.CPU
			l += s.Load1
			mu += s.MemUsed
			du += s.DiskUsed
		}
		n := float64(hi - lo)
		last := in[hi-1]
		out = append(out, Sample{TS: last.TS, CPU: c / n, Load1: l / n, MemUsed: mu / uint64(hi-lo), MemTotal: last.MemTotal, DiskUsed: du / uint64(hi-lo), DiskTotal: last.DiskTotal})
	}
	return out
}
