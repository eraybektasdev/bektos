package sites

import "fmt"

// DBTable is one table of a site's database.
type DBTable struct {
	Name   string `json:"name"`
	SizeKB int64  `json:"size_kb"`
	Rows   int64  `json:"rows"`
}

// DBInfo is a read-only overview of a WordPress site's database.
type DBInfo struct {
	Name          string    `json:"name"`
	SizeKB        int64     `json:"size_kb"`
	Tables        []DBTable `json:"tables"`
	Revisions     int64     `json:"revisions"`      // old post revisions
	SpamComments  int64     `json:"spam_comments"`  //
	TrashComments int64     `json:"trash_comments"` //
	Transients    int64     `json:"transients"`     // cached options (some expired)
	AutoloadKB    int64     `json:"autoload_kb"`    // loaded on every page view; >1000 KB slows the site
}

// DBOps are the fixed maintenance actions; there is deliberately no way to run arbitrary SQL.
var DBOps = map[string]bool{"info": true, "revisions": true, "spam": true, "trash": true, "transients": true, "optimize": true}

type DBResult struct {
	Info  *DBInfo  `json:"info,omitempty"`
	Steps []string `json:"steps,omitempty"`
}

func (DryRun) DB(string, string) (DBResult, error) {
	return DBResult{}, fmt.Errorf("dry-run modunda veritabanı işlemi yapılamaz (-agent-socket verin)")
}
