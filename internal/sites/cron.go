package sites

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// CronJob is one scheduled command of a site, run as the site's own unprivileged user.
type CronJob struct {
	ID       string `json:"id"`
	Schedule string `json:"schedule"` // 5-field cron expression or @hourly/@daily/@weekly/@monthly
	Command  string `json:"command"`
	Label    string `json:"label,omitempty"`
}

// CronOp: list | add | delete | log | wpcron (Enabled switches WordPress' built-in pseudo-cron to a real one)
type CronOp struct {
	Op      string   `json:"op"`
	ID      string   `json:"id,omitempty"`
	Job     *CronJob `json:"job,omitempty"`
	Enabled bool     `json:"enabled,omitempty"`
}

type CronResult struct {
	Jobs   []CronJob `json:"jobs"`
	WPCron bool      `json:"wpcron"` // WordPress: real cron replaces wp-cron.php page-load triggering
	Log    string    `json:"log,omitempty"`
}

const MaxCronJobs = 20

var (
	cronIDRe    = regexp.MustCompile(`^[0-9a-f]{8}$|^wpcron$`)
	cronFieldRe = regexp.MustCompile(`^(\*|[0-9]{1,2}(-[0-9]{1,2})?)(/[0-9]{1,2})?$`)
)

// ValidCronID reports whether s looks like an id the agent generates.
func ValidCronID(s string) bool { return cronIDRe.MatchString(s) }

// ValidateSchedule accepts a standard 5-field expression (numbers, ranges, lists, steps) or a few @shortcuts.
// Names (mon, jan) and anything else are refused so the value can go into a cron file verbatim.
func ValidateSchedule(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	switch s {
	case "@hourly", "@daily", "@weekly", "@monthly":
		return s, nil
	}
	f := strings.Split(s, " ")
	if len(f) != 5 {
		return "", fmt.Errorf("zamanlama 5 alanlı olmalı (dakika saat gün ay haftanın-günü) ya da @daily gibi")
	}
	lim := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for i, fld := range f {
		for _, part := range strings.Split(fld, ",") {
			if !cronFieldRe.MatchString(part) {
				return "", fmt.Errorf("geçersiz zamanlama alanı: %q", part)
			}
			base, step, _ := strings.Cut(part, "/")
			if step != "" {
				if n, _ := strconv.Atoi(step); n < 1 {
					return "", fmt.Errorf("adım 1'den küçük olamaz: %q", part)
				}
			}
			if base == "*" {
				continue
			}
			lo, hi, isRange := strings.Cut(base, "-")
			a, _ := strconv.Atoi(lo)
			b := a
			if isRange {
				b, _ = strconv.Atoi(hi)
			}
			if a < lim[i][0] || b > lim[i][1] || a > b {
				return "", fmt.Errorf("değer aralık dışı: %q", part)
			}
		}
	}
	return s, nil
}

// ValidateCronCommand allows one line of at most 500 characters without control characters.
func ValidateCronCommand(c string) (string, error) {
	c = strings.TrimSpace(c)
	if c == "" || len(c) > 500 {
		return "", fmt.Errorf("komut 1-500 karakter olmalı")
	}
	for _, r := range c {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("komut tek satır olmalı, kontrol karakteri içeremez")
		}
	}
	return c, nil
}

func ValidateCronLabel(l string) (string, error) {
	l = strings.TrimSpace(l)
	if len([]rune(l)) > 80 {
		return "", fmt.Errorf("etiket en fazla 80 karakter")
	}
	for _, r := range l {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("etiket kontrol karakteri içeremez")
		}
	}
	return l, nil
}
