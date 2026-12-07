// Package sites provisions hosted sites. Real provisioning is performed by the
// privileged panel-agent (later milestone); DryRun records intended steps only.
package sites

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

var Kinds = map[string]bool{"wordpress": true, "nextjs": true, "node": true, "static": true}

var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// ValidateDomain normalizes and validates a hostname. It rejects anything that
// could be abused in file paths or web-server config.
func ValidateDomain(d string) (string, error) {
	d = strings.ToLower(strings.TrimSpace(d))
	if len(d) > 253 || !domainRe.MatchString(d) {
		return "", fmt.Errorf("geçersiz alan adı")
	}
	return d, nil
}

// ValidHostname reports whether h is a plain host name as ValidateDomain accepts it.
func ValidHostname(h string) bool { _, err := ValidateDomain(h); return err == nil }

// Request describes a site to create.
type Request struct {
	Domain     string            `json:"domain"`
	Kind       string            `json:"kind"`
	AdminEmail string            `json:"admin_email,omitempty"`
	Port       int               `json:"port,omitempty"`     // node/nextjs: loopback port assigned by the panel
	RepoURL    string            `json:"repo_url,omitempty"` // node/nextjs: https git URL
	Branch     string            `json:"branch,omitempty"`
	Env        map[string]string `json:"env,omitempty"` // nil on redeploy = keep existing
	// WordPress install choices (all optional; empty = sensible default)
	PHPVersion    string `json:"php_version,omitempty"`
	WPVersion     string `json:"wp_version,omitempty"`
	Locale        string `json:"locale,omitempty"`
	Title         string `json:"title,omitempty"`
	AdminUser     string `json:"admin_user,omitempty"`
	AdminPassword string `json:"admin_password,omitempty"`
}

var (
	wpVersionRe  = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)
	wpLocaleRe   = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(_[a-z0-9]+)?$`)
	wpAdminRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{2,59}$`)
	phpVersionRe = regexp.MustCompile(`^[0-9]\.[0-9]{1,2}$`)
)

// ValidateWPOptions checks the optional WordPress install choices; nothing unvalidated reaches a command line.
func ValidateWPOptions(r Request) error {
	if r.PHPVersion != "" && !phpVersionRe.MatchString(r.PHPVersion) {
		return fmt.Errorf("geçersiz PHP sürümü")
	}
	if r.WPVersion != "" && !wpVersionRe.MatchString(r.WPVersion) {
		return fmt.Errorf("geçersiz WordPress sürümü")
	}
	if r.Locale != "" && !wpLocaleRe.MatchString(r.Locale) {
		return fmt.Errorf("geçersiz dil kodu")
	}
	if len(r.Title) > 100 || strings.ContainsAny(r.Title, "\r\n\x00") {
		return fmt.Errorf("site başlığı en fazla 100 karakter olmalı")
	}
	if r.AdminUser != "" && !wpAdminRe.MatchString(r.AdminUser) {
		return fmt.Errorf("yönetici kullanıcı adı 3-60 karakter olmalı (harf, rakam, . _ - @)")
	}
	if r.AdminPassword != "" && (len(r.AdminPassword) < 10 || len(r.AdminPassword) > 100 || strings.ContainsAny(r.AdminPassword, "\r\n\x00")) {
		return fmt.Errorf("yönetici parolası 10-100 karakter olmalı")
	}
	return nil
}

const (
	PortMin = 20000
	PortMax = 29999
)

var (
	repoRe   = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?/[A-Za-z0-9._~/-]{1,200}$`)
	branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	envKeyRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)
)

// ValidateRepoURL accepts only plain https URLs without credentials, query or fragment.
func ValidateRepoURL(u string) error {
	u = strings.TrimSpace(u)
	if !repoRe.MatchString(u) || strings.Contains(u, "..") {
		return fmt.Errorf("geçersiz depo adresi (https://... olmalı, kullanıcı adı/parola içermemeli)")
	}
	return nil
}

func ValidateBranch(b string) error {
	if !branchRe.MatchString(b) || strings.Contains(b, "..") {
		return fmt.Errorf("geçersiz dal adı")
	}
	return nil
}

// ValidateEnv checks environment variable names/values for a node app.
func ValidateEnv(env map[string]string) error {
	if len(env) > 100 {
		return fmt.Errorf("en fazla 100 ortam değişkeni")
	}
	for k, v := range env {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("geçersiz değişken adı: %s", k)
		}
		if k == "PORT" || k == "NODE_ENV" || k == "HOME" || k == "PATH" {
			return fmt.Errorf("%s panel tarafından yönetilir", k)
		}
		if len(v) > 4096 || strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("%s değeri geçersiz (satır sonu içeremez)", k)
		}
	}
	return nil
}

// Result is what provisioning produced. Credentials are shown once and never stored.
type Result struct {
	Steps       []string          `json:"steps"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

var emailRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,63}$`)

func ValidateEmail(e string) error {
	if !emailRe.MatchString(strings.TrimSpace(e)) {
		return fmt.Errorf("geçersiz e-posta")
	}
	return nil
}

// WPItem is an installed plugin or theme.
type WPItem struct {
	Slug          string `json:"slug"`
	Version       string `json:"version"`
	Status        string `json:"status"`
	UpdateVersion string `json:"update_version,omitempty"`
}

// WPInfo is what a read-only inspection of a WordPress install found.
type WPInfo struct {
	Core           string   `json:"core"`
	CoreUpdate     string   `json:"core_update,omitempty"`
	Plugins        []WPItem `json:"plugins"`
	Themes         []WPItem `json:"themes"`
	CoreModified   []string `json:"core_modified,omitempty"`   // core files that fail checksum verification
	PluginModified []string `json:"plugin_modified,omitempty"` // "plugin: file"
	UploadsPHP     []string `json:"uploads_php,omitempty"`     // PHP files inside wp-content/uploads
}

var backupNameRe = regexp.MustCompile(`^[0-9]{14}(-files|-db)?\.tar\.gz$`)

// ValidBackupName reports whether n has the shape of an archive the agent creates.
func ValidBackupName(n string) bool { return backupNameRe.MatchString(n) }

// BackupInfo describes one archive of a site.
type BackupInfo struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
	Local     bool      `json:"local"`  // archive is on this server's disk
	Remote    bool      `json:"remote"` // a copy exists in the configured remote storage
	Scope     string    `json:"scope"`  // all | files | db (derived from the archive name)
}

// Provisioner creates and removes the on-server resources of a site.
type Provisioner interface {
	Provision(Request) (Result, error)
	Deploy(Request) (Result, error) // node/nextjs: build a new release and switch to it
	Logs(domain string) (string, error)
	WPInfo(domain string) (WPInfo, error) // read-only inspection for security scans
	Deprovision(domain string) error
	Backup(domain string) (BackupInfo, error)
	Backups(domain string) ([]BackupInfo, error) // newest first
	Restore(domain, name string) (Result, error)
	DeleteBackup(domain, name string) error
	BackupAdmin(domain string, op BackupOp) (BackupResult, error)   // scoped backup, browse an archive, single file/folder restore, retention
	BackupOpen(domain, name string) (io.ReadCloser, int64, error)   // streams an archive for download (caller closes)
	Security(domain string, op SecurityOp) (SecurityResult, error)  // request filter (WAF-lite), malware scan, quarantine
	SFTP(domain string, op SFTPOp) (SFTPResult, error)              // per-site SFTP-only login (key and/or password)
	Import(domain string, op ImportOp) (Result, error)              // WordPress: bring in a cPanel / generic site archive
	Cache(domain string, op CacheOp) (CacheResult, error)           // WordPress: Redis object cache
	Ext(op ExtOp) (ExtResult, error)                                // small features: limits, traffic, services
	Protect(domain string, op ProtectOp) (ProtectResult, error)     // password-protected paths (Caddy basic_auth)
	Redirects(domain string, op RedirectOp) (RedirectResult, error) // path redirects (301/302), custom error pages, maintenance mode (Caddy)
	IPBlock(domain string, op IPBlockOp) (IPBlockResult, error)     // IP deny/allow lists and hotlink protection (Caddy matchers)
	Hosts(domain string, op HostOp) (HostResult, error)             // subdomains, parked domains and addon domains of a site (own Caddy files)
	SSL() ([]CertInfo, error)                                       // certificates Caddy holds, read-only
	SysUpdates(op UpdOp) (UpdResult, error)                         // OS security updates (apt)
	Apps(op AppOp) (AppResult, error)                               // Docker app store: single-container apps behind Caddy
	Mail(op MailOp) (MailResult, error)                             // Postfix, Dovecot, DKIM: domains, mailboxes, aliases
	Firewall(op FirewallOp) (FirewallResult, error)                 // nftables rules, blocked IPs, fail2ban
	Usage() ([]SiteUsage, error)                                    // read-only: disk and process use per site
	PHP(domain string, op PHPOp) (PHPResult, error)                 // WordPress: PHP version and limits
	PHPInstall(op PHPInstallOp) (PHPInstallResult, error)           // server-wide: list, install and remove PHP versions (apt, fixed allow-list, background job)
	Cron(domain string, op CronOp) (CronResult, error)              // scheduled commands run as the site user
	Remote(op RemoteOp) (RemoteResult, error)                       // off-server (S3-compatible) backup copies
	Push(src, dst, what string) (Result, error)                     // staging → live: code | db | all; backs up the target first, rolls back on failure
	Clone(src, dst, backup string, staging bool) (Result, error)    // WordPress copy to a new domain (from live or a backup)
	ExtraDB(domain string, op ExtraDBOp) (ExtraDBResult, error)     // additional MariaDB databases + users (WordPress sites)
	DB(domain, op string) (DBResult, error)                         // WordPress database overview and fixed maintenance actions
	DBTools(domain string, op DBToolOp) (DBToolResult, error)       // table maintenance, SQL import, privilege matrix, remote-access allowlist (WordPress sites)
	DBDumpOpen(domain, db string) (io.ReadCloser, int64, error)     // streams a gzip SQL dump of one database (caller closes; closing removes the temporary file)
	DBRemote(op DBRemoteOp) (DBRemoteStatus, error)                 // server-wide switch: does MariaDB listen beyond loopback (default off)
	Files(domain string, op FileOp) (FileResult, error)             // file manager (WordPress web root)
	WPUpdate(domain, target, slug string) (Result, error)           // core|plugin|theme|all; backs up first, rolls back on failure
	WPKit(domain string, op WPKitOp) (WPKitResult, error)           // WordPress Toolkit: wordpress.org search/install, WordPress users, serialize-safe search-replace, policy updates
	Move(domain string, op MoveOp) (MoveResult, error)              // primary-domain rename, import of a site archive that came from another server
}

// DryRun only describes what would be done.
type DryRun struct{}

func (DryRun) Provision(r Request) (Result, error) {
	steps := []string{
		"sistem kullanıcısı oluştur",
		"/srv/sites/" + r.Domain + " dizinini hazırla",
		"Caddy sanal host'u yaz ve otomatik SSL iste",
	}
	switch r.Kind {
	case "wordpress":
		steps = append(steps, "PHP-FPM havuzu oluştur", "veritabanı + kullanıcı oluştur", "WordPress indir ve wp-cli ile kur")
	case "nextjs", "node":
		steps = append(steps, "systemd servisi oluştur", "Git deploy anahtarı üret")
	}
	return Result{Steps: steps}, nil
}

func (d DryRun) Deploy(r Request) (Result, error) {
	return Result{Steps: []string{"git clone " + r.RepoURL, "npm ci && npm run build", "yeni sürüme geç ve servisi yeniden başlat"}}, nil
}

func (DryRun) WPInfo(string) (WPInfo, error) {
	return WPInfo{}, fmt.Errorf("dry-run modunda tarama yapılamaz (-agent-socket verin)")
}

func (DryRun) Logs(string) (string, error) { return "(dry-run: günlük yok)", nil }

func (DryRun) Deprovision(string) error { return nil }

func (DryRun) Backup(string) (BackupInfo, error) {
	return BackupInfo{}, fmt.Errorf("dry-run modunda yedek alınamaz (-agent-socket verin)")
}
func (DryRun) Backups(string) ([]BackupInfo, error) { return nil, nil }
func (DryRun) Restore(string, string) (Result, error) {
	return Result{}, fmt.Errorf("dry-run modunda geri yükleme yapılamaz (-agent-socket verin)")
}
func (DryRun) DeleteBackup(string, string) error { return nil }

// BackupAdmin: in dry-run only retention can be "set" (nothing on disk to protect); everything else needs the agent.
func (DryRun) BackupAdmin(_ string, op BackupOp) (BackupResult, error) {
	switch op.Op {
	case "set_keep", "get_keep":
		if op.Keep == 0 {
			op.Keep = DefaultBackupKeep
		}
		return BackupResult{Keep: op.Keep}, nil
	case "entries":
		return BackupResult{}, nil
	}
	return BackupResult{}, fmt.Errorf("dry-run modunda bu yedek işlemi yapılamaz (-agent-socket verin)")
}
func (DryRun) BackupOpen(string, string) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("dry-run modunda yedek indirilemez (-agent-socket verin)")
}
func (DryRun) WPUpdate(string, string, string) (Result, error) {
	return Result{}, fmt.Errorf("dry-run modunda güncelleme yapılamaz (-agent-socket verin)")
}

func (DryRun) Clone(string, string, string, bool) (Result, error) {
	return Result{}, fmt.Errorf("dry-run modunda klonlama yapılamaz (-agent-socket verin)")
}

func (DryRun) Push(string, string, string) (Result, error) {
	return Result{}, fmt.Errorf("dry-run modunda aktarım yapılamaz (-agent-socket verin)")
}
