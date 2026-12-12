package sites

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Yedek kapsamı: arşivin içeriği. Arşiv adının son eki kapsamı taşır (ek yok = all), böylece liste
// her arşivi açmadan kapsamı gösterebilir.
//
//	all   : dosyalar + veritabanı (WordPress) / kod + sürümler (uygulama)
//	files : yalnız dosyalar
//	db    : yalnız veritabanı dökümleri (yalnız WordPress)
const (
	BackupScopeAll   = "all"
	BackupScopeFiles = "files"
	BackupScopeDB    = "db"

	MaxBackupKeep     = 60   // site başına saklanabilecek en çok yerel yedek
	DefaultBackupKeep = 7    // ayar yapılmamışsa
	MaxBackupEntries  = 1000 // bir dizin listesinde en çok öğe
)

// ValidBackupScope reports whether s is a known scope ("" counts as all).
func ValidBackupScope(s string) bool {
	return s == "" || s == BackupScopeAll || s == BackupScopeFiles || s == BackupScopeDB
}

// NormBackupScope maps "" to all.
func NormBackupScope(s string) string {
	if s == "" {
		return BackupScopeAll
	}
	return s
}

// BackupScopeOf derives the scope from an archive name (the caller has validated the name).
func BackupScopeOf(name string) string {
	switch {
	case strings.HasSuffix(name, "-files.tar.gz"):
		return BackupScopeFiles
	case strings.HasSuffix(name, "-db.tar.gz"):
		return BackupScopeDB
	}
	return BackupScopeAll
}

// BackupSuffix is the archive-name suffix for a scope.
func BackupSuffix(scope string) string {
	switch scope {
	case BackupScopeFiles:
		return "-files"
	case BackupScopeDB:
		return "-db"
	}
	return ""
}

// ValidBackupKeep: 1..MaxBackupKeep.
func ValidBackupKeep(n int) bool { return n >= 1 && n <= MaxBackupKeep }

// BackupOp is one typed backup-management operation. Nothing here is executed as a shell string.
//
//	create       Scope (all|files|db)           → Backup
//	entries      Name, Path (a folder; "" = root) → Entries (one level, folders first)
//	restore_path Name, Path (a file or folder under the web root) → Steps
//	set_keep     Keep (1..MaxBackupKeep)         → Keep   (retention for this site's local archives)
//	get_keep                                     → Keep
//	job_start    Job (backup|restore|restore_path|upload) + the fields of that operation (Scope; Name; Name, Path; Name)
//	             → Job: the operation runs in the background (see BackupJob); a second job_start with the same
//	               parameters for the same site attaches to the running job
//	job_status   Job ("" = backup/restore/restore_path, "upload" = the remote copy), JobID (optional) → Job
type BackupOp struct {
	Op    string `json:"op"`
	Scope string `json:"scope,omitempty"`
	Name  string `json:"name,omitempty"`
	Path  string `json:"path,omitempty"`
	Keep  int    `json:"keep,omitempty"`
	Job   string `json:"job,omitempty"`
	JobID string `json:"job_id,omitempty"`
}

// Background backup operations (BackupOp job_start / job_status). A backup, restore or remote copy of a big site takes
// longer than anyone should hold a connection, and a connection that dropped used to lose the outcome: the agent
// finished the work and nobody could read the result. A job has an id; its state is kept in agent memory and, so that
// a restart of the agent is not mistaken for "never ran", in a small file per site.
const (
	BackupJobBackup      = "backup"
	BackupJobRestore     = "restore"
	BackupJobRestorePath = "restore_path"
	BackupJobUpload      = "upload"
)

// BackupJob is one such operation. State: running | done | failed | none (the agent knows no such job: never started,
// older than a day, or replaced by a newer one). A job that was running when the agent restarted is "failed" with an
// explanation: its outcome is unknown and must be checked by hand.
type BackupJob struct {
	ID       string      `json:"id"`
	Domain   string      `json:"domain"`
	Kind     string      `json:"kind"`
	Scope    string      `json:"scope,omitempty"`
	Name     string      `json:"name,omitempty"`
	Path     string      `json:"path,omitempty"`
	State    string      `json:"state"`
	Step     string      `json:"step,omitempty"`
	Error    string      `json:"error,omitempty"`
	Started  time.Time   `json:"started"`
	Finished *time.Time  `json:"finished,omitempty"`
	Backup   *BackupInfo `json:"backup,omitempty"` // done, kind backup
	Steps    []string    `json:"steps,omitempty"`  // done, kind restore / restore_path
}

// ValidBackupJobKind reports whether k names a background backup operation.
func ValidBackupJobKind(k string) bool {
	return k == BackupJobBackup || k == BackupJobRestore || k == BackupJobRestorePath || k == BackupJobUpload
}

// BackupEntry is one child of a folder inside an archive.
type BackupEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

type BackupResult struct {
	Backup    *BackupInfo   `json:"backup,omitempty"`
	Entries   []BackupEntry `json:"entries,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Scope     string        `json:"scope,omitempty"` // entries: what the archive holds (all|files|db)
	Steps     []string      `json:"steps,omitempty"`
	Keep      int           `json:"keep,omitempty"`
	Job       *BackupJob    `json:"job,omitempty"` // job_start / job_status
}

var globChars = regexp.MustCompile(`[*?\[\]\\]`)

// ValidBackupPath checks a path inside an archive: relative, no "." / ".." / empty segments, no
// control characters or glob/backslash characters, at most 512 bytes. A trailing slash is allowed
// and dropped. The returned path has no leading or trailing slash.
func ValidBackupPath(p string) (string, error) {
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return "", fmt.Errorf("yol boş")
	}
	if len(p) > 512 || strings.HasPrefix(p, "/") || globChars.MatchString(p) {
		return "", fmt.Errorf("geçersiz yol")
	}
	for _, r := range p {
		if r < 32 || r == 127 {
			return "", fmt.Errorf("geçersiz yol")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("geçersiz yol")
		}
	}
	return p, nil
}

// ValidBackupDir is ValidBackupPath for a folder to browse; "" and "/" mean the root.
func ValidBackupDir(p string) (string, error) {
	if p == "" || p == "/" {
		return "", nil
	}
	return ValidBackupPath(p)
}

// ValidateBackupOp checks the fields an op needs; the agent re-checks everything.
func ValidateBackupOp(op BackupOp) error {
	switch op.Op {
	case "create":
		if !ValidBackupScope(op.Scope) {
			return fmt.Errorf("kapsam: all, files veya db olmalı")
		}
	case "entries":
		if !ValidBackupName(op.Name) {
			return fmt.Errorf("geçersiz yedek adı")
		}
		if _, err := ValidBackupDir(op.Path); err != nil {
			return err
		}
	case "restore_path":
		if !ValidBackupName(op.Name) {
			return fmt.Errorf("geçersiz yedek adı")
		}
		if _, err := ValidBackupPath(op.Path); err != nil {
			return err
		}
	case "set_keep":
		if !ValidBackupKeep(op.Keep) {
			return fmt.Errorf("saklama sayısı 1 ile %d arasında olmalı", MaxBackupKeep)
		}
	case "get_keep":
	case "job_start":
		switch op.Job {
		case BackupJobBackup:
			return ValidateBackupOp(BackupOp{Op: "create", Scope: op.Scope})
		case BackupJobRestore, BackupJobUpload:
			if !ValidBackupName(op.Name) {
				return fmt.Errorf("geçersiz yedek adı")
			}
		case BackupJobRestorePath:
			return ValidateBackupOp(BackupOp{Op: "restore_path", Name: op.Name, Path: op.Path})
		default:
			return fmt.Errorf("bilinmeyen iş türü")
		}
	case "job_status":
		if op.Job != "" && op.Job != BackupJobUpload {
			return fmt.Errorf("bilinmeyen iş türü")
		}
		if op.JobID != "" && !ValidBackupJobID(op.JobID) {
			return fmt.Errorf("geçersiz iş kimliği")
		}
	default:
		return fmt.Errorf("bilinmeyen yedek işlemi")
	}
	return nil
}

var backupJobIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidBackupJobID: an id as the agent makes them (16 hex digits).
func ValidBackupJobID(id string) bool { return backupJobIDRe.MatchString(id) }
