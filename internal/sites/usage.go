package sites

// SiteUsage is what one site currently consumes. Disk sizes are in KiB.
type SiteUsage struct {
	Domain   string  `json:"domain"`
	DiskKB   int64   `json:"disk_kb"`   // the site's home directory (files, releases, uploads)
	BackupKB int64   `json:"backup_kb"` // its backup archives on this server
	RSSKB    int64   `json:"rss_kb"`    // resident memory of the site user's running processes
	CPU      float64 `json:"cpu"`       // summed %CPU of those processes (averaged over each process's lifetime)
	Procs    int     `json:"procs"`
}
