package sites

import (
	"fmt"
	"strings"
	"time"
)

// PHPInstallOp is the server-wide PHP version manager (not tied to a site).
//
//	list      installed and installable versions, repository state, free disk, last job
//	status    only the last/running job (cheap, for polling)
//	install   start installing php<Version>-fpm and the extensions WordPress needs (background job)
//	remove    start removing an installed version nothing uses (background job)
//	repo_add  start enabling the third-party Ondřej Surý PHP repository (Ubuntu only; background job)
type PHPInstallOp struct {
	Op      string `json:"op"`
	Version string `json:"version,omitempty"`
}

// PHPVerSpec is one entry of the fixed list of versions the panel may install. There is no free package name
// anywhere: the version must be in this list and every package name is derived from it.
type PHPVerSpec struct {
	Version string
	EOL     string // last day of security support (php.net), YYYY-MM-DD; after it the panel refuses to install the version
}

// PHPInstallable is the only list the panel installs from. Older versions (8.1 and below) are not offered because
// their security support has ended. The dates are copied from php.net and age: update this list when a version is added.
var PHPInstallable = []PHPVerSpec{
	{"8.2", "2026-12-31"},
	{"8.3", "2027-12-31"},
	{"8.4", "2028-12-31"},
	{"8.5", "2029-12-31"},
}

// PHPInstallMinFreeMB is the free space (smallest of /usr and /var) required before an installation starts.
const PHPInstallMinFreeMB = 1024

// PHPPackages are the packages installed for one version, built from the (validated) version only.
func PHPPackages(ver string) []string {
	var p []string
	for _, ext := range []string{"fpm", "cli", "common", "mysql", "curl", "gd", "mbstring", "xml", "zip", "intl"} {
		p = append(p, "php"+ver+"-"+ext)
	}
	return p
}

// PHPSpec finds a version in the allow-list.
func PHPSpec(ver string) (PHPVerSpec, bool) {
	for _, s := range PHPInstallable {
		if s.Version == ver {
			return s, true
		}
	}
	return PHPVerSpec{}, false
}

// PHPExpired reports whether the version's security support has ended on the given day.
func PHPExpired(s PHPVerSpec, now time.Time) bool {
	t, err := time.Parse("2006-01-02", s.EOL)
	return err == nil && now.After(t.Add(24*time.Hour))
}

// ValidatePHPInstallVersion accepts only a version from the allow-list.
func ValidatePHPInstallVersion(ver string) (PHPVerSpec, error) {
	s, ok := PHPSpec(ver)
	if !ok {
		var l []string
		for _, v := range PHPInstallable {
			l = append(l, v.Version)
		}
		return s, fmt.Errorf("PHP sürümü izinli listede değil (izinli: %s)", strings.Join(l, ", "))
	}
	return s, nil
}

// PHPVersionInfo is one row of the version list.
type PHPVersionInfo struct {
	Version     string   `json:"version"`
	Installed   bool     `json:"installed"`
	Managed     bool     `json:"managed"`                // in the allow-list: the panel may install and remove it
	Available   bool     `json:"available"`              // the configured repositories offer php<version>-fpm
	Candidate   string   `json:"candidate,omitempty"`    // package version apt would install
	Default     bool     `json:"default"`                // the `php` command; new sites, webmail and Adminer use it
	Pools       int      `json:"pools"`                  // PHP-FPM pools of this version (sites, webmail, Adminer)
	EOL         string   `json:"eol,omitempty"`          // security support ends
	Expired     bool     `json:"expired"`                // that day has passed
	Missing     []string `json:"missing,omitempty"`      // installed, but WordPress extensions are missing
	CanInstall  bool     `json:"can_install"`            // managed, not installed, not expired, offered by a repository
	CanRemove   bool     `json:"can_remove"`             // managed, installed, no pool, not the default, not the last one
	RemoveBlock string   `json:"remove_block,omitempty"` // why it cannot be removed
}

// PHPRepo is the state of the Ondřej Surý repository (the only way to get more than one PHP on Ubuntu 24.04).
type PHPRepo struct {
	Ubuntu  bool `json:"ubuntu"`  // repo_add only works on Ubuntu
	Enabled bool `json:"enabled"` // a source file for ppa:ondrej/php exists
}

// PHPJob is a background install/remove. State: running | done | failed. Output is the tail of the last failing
// command's output (shortened); progress is the sequence of stages, not per-package percentages.
type PHPJob struct {
	Action   string     `json:"action"` // install | remove | repo_add
	Version  string     `json:"version,omitempty"`
	State    string     `json:"state"`
	Step     string     `json:"step"` // what is running now
	Steps    []string   `json:"steps"`
	Error    string     `json:"error,omitempty"`
	Output   string     `json:"output,omitempty"`
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
}

type PHPInstallResult struct {
	Versions     []PHPVersionInfo `json:"versions"`
	Repo         PHPRepo          `json:"repo"`
	DiskFreeMB   int64            `json:"disk_free_mb"`
	DiskNeededMB int64            `json:"disk_needed_mb"`
	Job          *PHPJob          `json:"job,omitempty"`
	Steps        []string         `json:"steps,omitempty"`
}

// PHPInstall: dry-run has no apt; listing shows the allow-list with nothing installed.
func (DryRun) PHPInstall(op PHPInstallOp) (PHPInstallResult, error) {
	switch op.Op {
	case "list", "status":
		r := PHPInstallResult{Versions: []PHPVersionInfo{}, DiskNeededMB: PHPInstallMinFreeMB}
		for _, s := range PHPInstallable {
			r.Versions = append(r.Versions, PHPVersionInfo{Version: s.Version, Managed: true, EOL: s.EOL, Expired: PHPExpired(s, time.Now())})
		}
		return r, nil
	}
	return PHPInstallResult{}, fmt.Errorf("dry-run modunda PHP sürümü kurulamaz (-agent-socket verin)")
}
