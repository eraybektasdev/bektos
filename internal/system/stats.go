// Package system reports basic host information.
package system

import (
	"os"
	"runtime"
	"time"
)

var started = time.Now()

type Info struct {
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	CPUs          int    `json:"cpus"`
	GoVersion     string `json:"go_version"`
	PanelUptimeS  int64  `json:"panel_uptime_seconds"`
	MemAllocBytes uint64 `json:"mem_alloc_bytes"`
}

func Get() Info {
	h, _ := os.Hostname()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return Info{h, runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version(),
		int64(time.Since(started).Seconds()), m.Alloc}
}
