package sites

import (
	"fmt"
	"regexp"
)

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

// MaxExtraDBs is the per-site cap on additional databases (each comes with its own MariaDB user).
const MaxExtraDBs = 5

// DBLimit is the ceiling for the extra-database name suffix length.
const DBLimit = 16

// ExtraDBOp is a typed action on a site's additional databases; there is no free-form SQL.
type ExtraDBOp struct {
	Op   string `json:"op"`             // list | create | reset_password | delete
	Name string `json:"name,omitempty"` // only the part AFTER the site prefix
}

// ExtraDBInfo describes one additional database; the MariaDB user carries the same name.
type ExtraDBInfo struct {
	Name   string `json:"name"`    // suffix the user chose
	DB     string `json:"db"`      // full database name (also the user name)
	User   string `json:"user"`    //
	SizeKB int64  `json:"size_kb"` //
	Tables int    `json:"tables"`  //
}

// ExtraDBResult is the answer of an ExtraDBOp. Password is set only by create / reset_password.
type ExtraDBResult struct {
	DBs      []ExtraDBInfo `json:"dbs"`
	Created  *ExtraDBInfo  `json:"created,omitempty"`
	Password string        `json:"password,omitempty"`
	Max      int           `json:"max"`
	Prefix   string        `json:"prefix,omitempty"` // "<site prefix>_": shown in the UI in front of the name
	Steps    []string      `json:"steps,omitempty"`
}

var extraNameRe = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)

var extraReserved = map[string]bool{"main": true, "mysql": true, "test": true}

// ValidateExtraDBName checks the user-chosen suffix. It never normalizes (no lower-casing): odd input is rejected.
func ValidateExtraDBName(s string) (string, error) {
	if !extraNameRe.MatchString(s) {
		return "", fmt.Errorf("ad küçük harfle başlamalı; yalnızca küçük harf ve rakam içermeli, en çok %d karakter olmalı", DBLimit)
	}
	if extraReserved[s] {
		return "", fmt.Errorf("bu ad ayrılmış")
	}
	return s, nil
}

func (DryRun) ExtraDB(string, ExtraDBOp) (ExtraDBResult, error) {
	return ExtraDBResult{}, fmt.Errorf("dry-run modunda veritabanı işlemi yapılamaz (-agent-socket verin)")
}
