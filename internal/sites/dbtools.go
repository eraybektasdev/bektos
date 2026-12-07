package sites

import (
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// Veritabanı araçları (WordPress siteleri): SQL dökümü indirme / yükleme, tablo bakımı, MariaDB kullanıcı-yetki
// matrisi, uzaktan erişim izin listesi. Hepsi tiplenmiş işlemlerdir; serbest SQL çalıştırılmaz.

// DBToolOp is one typed action on a site's databases.
type DBToolOp struct {
	Op      string   `json:"op"`                // tables | maintain | privileges | import | remote_list | remote_add | remote_del
	DB      string   `json:"db,omitempty"`      // "" or "main": the site's main database; otherwise the suffix of an additional one
	Action  string   `json:"action,omitempty"`  // maintain: check | analyze | optimize | repair
	Tables  []string `json:"tables,omitempty"`  // maintain: empty = every table
	File    string   `json:"file,omitempty"`    // import: the staged upload (see ValidSQLStaged)
	Wipe    bool     `json:"wipe,omitempty"`    // import: drop the database's existing tables first
	Address string   `json:"address,omitempty"` // remote_add / remote_del: IPv4, IPv4 CIDR (/24 or narrower) or IPv6 address
}

// DBTableInfo is one base table of a database (sizes in KB).
type DBTableInfo struct {
	Name      string `json:"name"`
	Engine    string `json:"engine"`
	Rows      int64  `json:"rows"` // estimate for InnoDB
	DataKB    int64  `json:"data_kb"`
	IndexKB   int64  `json:"index_kb"`
	FreeKB    int64  `json:"free_kb"` // reclaimable space ("overhead"): what OPTIMIZE gives back
	Collation string `json:"collation,omitempty"`
}

// DBTableResult is the verdict of check/analyze/optimize/repair for one table.
type DBTableResult struct {
	Table   string `json:"table"`
	Status  string `json:"status"` // ok | warning | error
	Message string `json:"message"`
}

// DBPrivUser is one MariaDB account of the site and what it may do on each of the site's databases.
type DBPrivUser struct {
	User         string              `json:"user"`
	Host         string              `json:"host"`
	Remote       bool                `json:"remote"`   // host is not the local machine
	MaxConn      int                 `json:"max_conn"` // 0 = server default
	Grants       map[string]string   `json:"grants"`   // db key ("main" or suffix) -> all | custom (absent = no access)
	Privileges   map[string][]string `json:"privileges,omitempty"`
	GrantOption  bool                `json:"grant_option,omitempty"`  // may pass its rights on
	Global       []string            `json:"global,omitempty"`        // server-wide rights beyond USAGE (never expected)
	OtherSchemas []string            `json:"other_schemas,omitempty"` // schemas outside the site this account can reach (never expected)
	Warnings     []string            `json:"warnings,omitempty"`
}

// DBPrivDB is one column of the matrix.
type DBPrivDB struct {
	Key  string `json:"key"`  // "main" or the extra database's suffix
	Name string `json:"name"` // full MariaDB name
}

type DBPrivMatrix struct {
	DBs   []DBPrivDB   `json:"dbs"`
	Users []DBPrivUser `json:"users"`
}

// DBRemoteEntry is one MariaDB account that may connect from the given address.
type DBRemoteEntry struct {
	DB      string `json:"db"`      // "main" or the extra database's suffix
	User    string `json:"user"`    // MariaDB user name
	Host    string `json:"host"`    // as MariaDB stores it (a.b.c.d, a.b.c.0/255.255.255.0, an IPv6 address)
	Address string `json:"address"` // the same in the form the user types (CIDR)
	Managed bool   `json:"managed"` // created by the panel (a form the panel itself would have written)
}

// DBRemoteInfo is a site's remote-access allowlist. Entries exist only while the server accepts remote connections.
type DBRemoteInfo struct {
	Listening bool            `json:"listening"` // MariaDB accepts connections on a non-loopback address
	Entries   []DBRemoteEntry `json:"entries"`
	Max       int             `json:"max"`
	Firewall  string          `json:"firewall,omitempty"` // a warning when the panel firewall would drop port 3306
}

// DBToolResult is the answer of a DBToolOp. Password is set only by remote_add and is never stored.
type DBToolResult struct {
	DB       string          `json:"db,omitempty"` // full database name the op ran on
	Tables   []DBTableInfo   `json:"tables,omitempty"`
	Results  []DBTableResult `json:"results,omitempty"`
	Matrix   *DBPrivMatrix   `json:"matrix,omitempty"`
	Remote   *DBRemoteInfo   `json:"remote,omitempty"`
	Password string          `json:"password,omitempty"`
	Steps    []string        `json:"steps,omitempty"`
}

// DBRemoteOp is the server-wide switch behind the per-site allowlists: whether MariaDB listens beyond loopback at all.
type DBRemoteOp struct {
	Op          string `json:"op"`                     // get | enable | disable
	DropEntries bool   `json:"drop_entries,omitempty"` // disable: also remove every remote account of the panel's sites
}

// DBRemoteStatus is the answer of a DBRemoteOp.
type DBRemoteStatus struct {
	Listening bool     `json:"listening"`
	Managed   bool     `json:"managed"`  // the listener is set by the panel's own config file
	Accounts  int      `json:"accounts"` // remote accounts of the panel's sites
	Firewall  string   `json:"firewall,omitempty"`
	Steps     []string `json:"steps,omitempty"`
}

const (
	MaxRemoteEntries = 10  // remote accounts per site
	MaxMaintTables   = 200 // tables per maintenance request
	MaxSQLUpload     = 8 << 30
)

var DBToolOps = map[string]bool{"tables": true, "maintain": true, "privileges": true, "import": true, "remote_list": true, "remote_add": true, "remote_del": true}

// DBMaintActions: the table maintenance statements. repair rewrites data files and may drop unreadable rows, so the
// API asks for confirmation and the agent takes a backup first.
var DBMaintActions = map[string]bool{"check": true, "analyze": true, "optimize": true, "repair": true}

var tableNameRe = regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`)

// ValidTableName is the only form a table name may take before it is looked up; it is also checked against the live list.
func ValidTableName(s string) bool { return tableNameRe.MatchString(s) }

// NormDBSel turns the db selector into "main" or a validated extra-database suffix.
func NormDBSel(s string) (string, error) {
	if s == "" || s == "main" {
		return "main", nil
	}
	return ValidateExtraDBName(s)
}

var sqlStagedRe = regexp.MustCompile(`^sql-[0-9]{1,18}-[A-Za-z0-9][A-Za-z0-9._-]{0,99}\.(sql|sql\.gz)$`)

// ValidSQLStaged checks the name of an uploaded dump as the agent sees it: "sql-<site id>-<name>.sql[.gz]", plain file name.
func ValidSQLStaged(n string) bool { return sqlStagedRe.MatchString(n) && !strings.Contains(n, "..") }

var sqlUserNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}\.(sql|sql\.gz)$`)

// ValidSQLUploadName is the name the user gives an upload (no path, .sql or .sql.gz).
func ValidSQLUploadName(n string) bool {
	return sqlUserNameRe.MatchString(n) && !strings.Contains(n, "..")
}

// StagedSQLName builds the staged name; the site id keeps one site's upload out of another site's import.
func StagedSQLName(siteID int64, name string) string {
	return "sql-" + strconv.FormatInt(siteID, 10) + "-" + name
}

// RemoteAddr is a validated remote-access address.
type RemoteAddr struct {
	Host    string // MariaDB host part
	Display string // canonical form shown to the user
	Single  bool   // one address (not a range)
}

// NormRemoteAddr accepts one IPv4 address, an IPv4 range from /24 to /32, or one IPv6 address. Host names, "%", wildcards,
// loopback, unspecified, multicast and link-local addresses are refused: the allowlist is a short list of known machines.
func NormRemoteAddr(s string) (RemoteAddr, error) {
	s = strings.TrimSpace(s)
	bad := fmt.Errorf("geçerli bir IPv4 adresi, IPv4 CIDR aralığı (en geniş /24) ya da IPv6 adresi yazın (örn. 203.0.113.9 ya da 203.0.113.0/24)")
	if s == "" || len(s) > 64 || strings.ContainsAny(s, " %*'\"`\\;,") {
		return RemoteAddr{}, bad
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil || !p.Addr().Is4() {
			return RemoteAddr{}, bad
		}
		if p.Bits() < 24 {
			return RemoteAddr{}, fmt.Errorf("aralık çok geniş: en geniş izin verilen /24 (256 adres)")
		}
		p = p.Masked()
		if err := checkRemoteIP(p.Addr()); err != nil {
			return RemoteAddr{}, err
		}
		if p.Bits() == 32 {
			return RemoteAddr{Host: p.Addr().String(), Display: p.Addr().String(), Single: true}, nil
		}
		return RemoteAddr{Host: p.Addr().String() + "/" + maskOf(p.Bits()), Display: p.String()}, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return RemoteAddr{}, bad
	}
	a = a.Unmap()
	if err := checkRemoteIP(a); err != nil {
		return RemoteAddr{}, err
	}
	return RemoteAddr{Host: a.String(), Display: a.String(), Single: true}, nil
}

func checkRemoteIP(a netip.Addr) error {
	if !a.IsValid() || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() || a.IsLinkLocalUnicast() || a.IsInterfaceLocalMulticast() {
		return fmt.Errorf("bu adres uzaktan erişim için kullanılamaz (boş, yerel, çok noktaya yayın ya da bağlantı-yerel adres)")
	}
	return nil
}

func maskOf(bits int) string {
	m := uint32(0xffffffff) << (32 - bits)
	return fmt.Sprintf("%d.%d.%d.%d", byte(m>>24), byte(m>>16), byte(m>>8), byte(m))
}

// RemoteHostDisplay turns a MariaDB host ("a.b.c.0/255.255.255.0") back into the CIDR form; other hosts come back unchanged.
func RemoteHostDisplay(h string) string {
	ip, mask, ok := strings.Cut(h, "/")
	if !ok {
		return h
	}
	m, err := netip.ParseAddr(mask)
	if err != nil || !m.Is4() {
		return h
	}
	b := m.As4()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n := 0
	for v&0x80000000 != 0 {
		n++
		v <<= 1
	}
	if v != 0 {
		return h
	}
	return ip + "/" + strconv.Itoa(n)
}

// ValidateDBToolOp checks the shape of an op; the agent repeats it and also checks names against the live database.
func ValidateDBToolOp(op DBToolOp) error {
	if !DBToolOps[op.Op] {
		return fmt.Errorf("bilinmeyen veritabanı aracı işlemi")
	}
	if _, err := NormDBSel(op.DB); err != nil {
		return err
	}
	switch op.Op {
	case "maintain":
		if !DBMaintActions[op.Action] {
			return fmt.Errorf("bakım işlemi: check, analyze, optimize veya repair olmalı")
		}
		if len(op.Tables) > MaxMaintTables {
			return fmt.Errorf("bir istekte en çok %d tablo seçilebilir", MaxMaintTables)
		}
		for _, t := range op.Tables {
			if !ValidTableName(t) {
				return fmt.Errorf("geçersiz tablo adı")
			}
		}
	case "import":
		if !ValidSQLStaged(op.File) {
			return fmt.Errorf("geçersiz döküm dosyası adı (.sql ya da .sql.gz)")
		}
	case "remote_add", "remote_del":
		if op.Op == "remote_add" {
			if _, err := NormRemoteAddr(op.Address); err != nil {
				return err
			}
		} else if a := strings.TrimSpace(op.Address); a == "" || len(a) > 255 {
			return fmt.Errorf("adres gerekli")
		}
	}
	return nil
}

func (DryRun) DBTools(string, DBToolOp) (DBToolResult, error) {
	return DBToolResult{}, fmt.Errorf("dry-run modunda veritabanı aracı çalıştırılamaz (-agent-socket verin)")
}

func (DryRun) DBDumpOpen(string, string) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("dry-run modunda veritabanı dökümü alınamaz (-agent-socket verin)")
}

func (DryRun) DBRemote(op DBRemoteOp) (DBRemoteStatus, error) {
	if op.Op == "get" {
		return DBRemoteStatus{}, nil
	}
	return DBRemoteStatus{}, fmt.Errorf("dry-run modunda uzaktan erişim değiştirilemez (-agent-socket verin)")
}
