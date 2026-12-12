package sites

import "fmt"

// RemoteConfig is what the admin enters for off-server backups (S3-compatible storage).
// The secret is stored root-only by the agent and never returned.
type RemoteConfig struct {
	Endpoint   string `json:"endpoint"` // empty = AWS S3
	Region     string `json:"region"`
	Bucket     string `json:"bucket"`
	Prefix     string `json:"prefix"`
	AccessKey  string `json:"access_key"`
	SecretKey  string `json:"secret_key"`           // blank on an existing config = keep the stored one
	Passphrase string `json:"passphrase,omitempty"` // blank on an existing config = keep the stored one (turn encryption off with ClearPassphrase)
	// ClearPassphrase switches encryption off: new copies are uploaded unencrypted, and the encrypted copies already in
	// the depot can no longer be opened without the passphrase.
	ClearPassphrase bool `json:"clear_passphrase,omitempty"`
	Keep            int  `json:"keep"`
}

type RemoteStatus struct {
	Configured bool   `json:"configured"`
	Endpoint   string `json:"endpoint,omitempty"`
	Region     string `json:"region,omitempty"`
	Bucket     string `json:"bucket,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
	AccessKey  string `json:"access_key,omitempty"` // shown so the admin can recognise it; the secret never is
	Encrypted  bool   `json:"encrypted"`
	Keep       int    `json:"keep,omitempty"`
}

// RemoteOp: set | clear | status | test | upload | list | delete
type RemoteOp struct {
	Op     string        `json:"op"`
	Domain string        `json:"domain,omitempty"`
	Name   string        `json:"name,omitempty"`
	Config *RemoteConfig `json:"config,omitempty"`
}

type RemoteResult struct {
	Status  *RemoteStatus `json:"status,omitempty"`
	Backups []BackupInfo  `json:"backups,omitempty"`
}

func (DryRun) Remote(op RemoteOp) (RemoteResult, error) {
	if op.Op == "status" {
		return RemoteResult{Status: &RemoteStatus{}}, nil
	}
	if op.Op == "list" {
		return RemoteResult{}, nil
	}
	return RemoteResult{}, fmt.Errorf("dry-run modunda uzak yedek kullanılamaz (-agent-socket verin)")
}

func (DryRun) Cron(domain string, op CronOp) (CronResult, error) {
	if op.Op == "list" || op.Op == "log" {
		return CronResult{Jobs: []CronJob{}}, nil
	}
	return CronResult{}, fmt.Errorf("dry-run modunda zamanlı görev kullanılamaz (-agent-socket verin)")
}

func (DryRun) PHP(domain string, op PHPOp) (PHPResult, error) {
	if op.Op == "info" {
		return PHPResult{Version: "dry-run", Installed: []string{}, Defaults: PHPDefaults}, nil
	}
	return PHPResult{}, fmt.Errorf("dry-run modunda PHP ayarı kullanılamaz (-agent-socket verin)")
}

func (DryRun) Usage() ([]SiteUsage, error) { return []SiteUsage{}, nil }

func (DryRun) Firewall(op FirewallOp) (FirewallResult, error) {
	if op.Op == "status" {
		return FirewallResult{Config: FirewallConfig{Ports: []int{}, Blocked: []string{}}, AlwaysOpen: []int{}, Jails: []F2BJail{}}, nil
	}
	return FirewallResult{}, fmt.Errorf("dry-run modunda güvenlik duvarı kullanılamaz (-agent-socket verin)")
}

func (DryRun) Mail(op MailOp) (MailResult, error) {
	return MailResult{Ports: []int{25, 587, 993}, Domains: []MailDomain{}}, nil
}

func (DryRun) Security(domain string, op SecurityOp) (SecurityResult, error) {
	return SecurityResult{Findings: []MalwareFinding{}, CoreModified: []string{}, Clam: "skipped"}, nil
}

func (DryRun) SFTP(domain string, op SFTPOp) (SFTPResult, error) {
	return SFTPResult{Port: 22}, nil
}

func (DryRun) Cache(domain string, op CacheOp) (CacheResult, error) { return CacheResult{}, nil }

func (DryRun) Import(domain string, op ImportOp) (Result, error) {
	return Result{Steps: []string{"arşiv açılır", "veritabanı ve dosyalar içe aktarılır", "adresler yeni alan adına çevrilir"}}, nil
}

func (DryRun) Apps(op AppOp) (AppResult, error) {
	return AppResult{Catalog: AppCatalog(), Installed: []AppInst{}}, nil
}

func (DryRun) SysUpdates(op UpdOp) (UpdResult, error) { return UpdResult{Pending: []PkgUpdate{}}, nil }

func (DryRun) SSL() ([]CertInfo, error) { return []CertInfo{}, nil }

func (DryRun) Protect(string, ProtectOp) (ProtectResult, error) {
	return ProtectResult{Rules: []ProtectRule{}}, nil
}

// Redirects: in dry-run there is no vhost to edit; reading shows an empty configuration.
func (DryRun) Redirects(_ string, op RedirectOp) (RedirectResult, error) {
	if op.Op == "get" {
		d, _ := NormMaintenance(Maintenance{})
		return RedirectResult{Config: RedirectConfig{Rules: []RedirectRule{}, Pages: []ErrorPage{}, Maintenance: d}}, nil
	}
	return RedirectResult{}, fmt.Errorf("dry-run modunda yönlendirme yapılamaz (-agent-socket verin)")
}

// IPBlock: in dry-run there is no vhost to edit; reading shows an empty configuration.
func (DryRun) IPBlock(_ string, op IPBlockOp) (IPBlockResult, error) {
	if op.Op == "get" {
		c := EmptyIPBlock()
		c.Hotlink.Extensions = append([]string(nil), DefaultHotlinkExtensions...)
		return IPBlockResult{Config: c}, nil
	}
	return IPBlockResult{}, fmt.Errorf("dry-run modunda IP engeli yapılamaz (-agent-socket verin)")
}

// Hosts: in dry-run there is no vhost to write; reading shows an empty list.
func (DryRun) Hosts(_ string, op HostOp) (HostResult, error) {
	if op.Op == "list" {
		return HostResult{Hosts: []HostEntry{}, Info: HostInfo{SiteKind: "static", Docroots: true, Dirs: []string{}}}, nil
	}
	return HostResult{}, fmt.Errorf("dry-run modunda alan adı eklenemez (-agent-socket verin)")
}

// WPKit: dry-run has no WordPress to ask; reading shows empty lists, changes are refused.
func (DryRun) WPKit(_ string, op WPKitOp) (WPKitResult, error) {
	switch op.Op {
	case "users":
		return WPKitResult{Users: []WPUser{}, Roles: []string{}}, nil
	case "search":
		return WPKitResult{Items: []WPFound{}}, nil
	}
	return WPKitResult{}, fmt.Errorf("dry-run modunda WordPress araçları çalışmaz (-agent-socket verin)")
}

func (DryRun) Ext(op ExtOp) (ExtResult, error) {
	if op.Op == "catalog.install" {
		return ExtResult{}, fmt.Errorf("dry-run modunda uygulama kurulamaz (-agent-socket verin)")
	}
	return ExtResult{Data: []byte("null")}, nil
}
