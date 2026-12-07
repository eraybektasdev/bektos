package sites

import (
	"fmt"
	"strings"
)

// Site taşıma: birincil alan adını değiştirme (rename) ve sunucudan sunucuya aktarım (inspect + import). Kullanıcı girdisi
// ajan komutlarına yalnızca burada doğrulanmış hâliyle girer.

// MoveOp is one typed operation of the move feature.
//
//	preflight  Domain (site), To (optional new address): what is in the way and what is carried over; changes nothing
//	rename     Domain (site), To (new address), RedirectOld (leave a permanent redirect from the old address)
//	inspect    From (the domain the archive was made under), Archive: what the archive holds (fetched from remote storage if needed)
//	import     From, Archive, To: create a new site from an archive that came from another server
type MoveOp struct {
	Op          string `json:"op"`
	To          string `json:"to,omitempty"`
	From        string `json:"from,omitempty"`
	Archive     string `json:"archive,omitempty"`
	RedirectOld bool   `json:"redirect_old,omitempty"`
}

// MoveResult is what the agent reports back.
type MoveResult struct {
	Steps       []string          `json:"steps,omitempty"`
	Kind        string            `json:"kind,omitempty"`     // wordpress | static | app
	Blockers    []string          `json:"blockers,omitempty"` // reasons the operation cannot run now (preflight, inspect)
	Warnings    []string          `json:"warnings,omitempty"` // things that do not carry over or need attention afterwards
	Carried     []string          `json:"carried,omitempty"`  // what moves along (vhost rules, cron jobs ...)
	SizeKB      int64             `json:"size_kb,omitempty"`  // the site's size on disk (preflight) or the archive's size (inspect)
	FreeKB      int64             `json:"free_kb,omitempty"`  // free space where sites live
	Backup      string            `json:"backup,omitempty"`   // rename: the safety archive of the old site (kept on this server)
	Credentials map[string]string `json:"credentials,omitempty"`
}

// NormMoveOp validates and normalises an operation; domain is the site the request is about (empty for import).
func NormMoveOp(domain string, op MoveOp) (MoveOp, error) {
	switch op.Op {
	case "preflight", "rename", "inspect", "import":
	default:
		return op, fmt.Errorf("bilinmeyen taşıma işlemi")
	}
	var err error
	if op.To != "" {
		if op.To, err = ValidateDomain(op.To); err != nil {
			return op, fmt.Errorf("yeni alan adı: %w", err)
		}
	}
	if op.Op == "rename" || op.Op == "import" {
		if op.To == "" {
			return op, fmt.Errorf("yeni alan adı gerekli")
		}
	}
	if op.Op == "rename" || op.Op == "preflight" {
		if domain == "" {
			return op, fmt.Errorf("site gerekli")
		}
		if op.To == domain {
			return op, fmt.Errorf("yeni alan adı sitenin şimdiki adıyla aynı")
		}
		if op.To != "" && (op.To == "www."+domain || strings.TrimPrefix(domain, "www.") == op.To) {
			return op, fmt.Errorf("www ekini eklemek ya da kaldırmak için taşıma gerekmez: siteler zaten www adresini ana adrese yönlendirir")
		}
	}
	if op.Op == "inspect" || op.Op == "import" {
		if op.From, err = ValidateDomain(op.From); err != nil {
			return op, fmt.Errorf("kaynak alan adı: %w", err)
		}
		if !ValidBackupName(op.Archive) {
			return op, fmt.Errorf("geçersiz yedek adı")
		}
	}
	return op, nil
}

// ReplaceDomain swaps a host name for another inside configuration text: whole names only, so renaming shop.com leaves
// myshop.com and shop.com.tr alone, while www.shop.com (and a path like /srv/sites/shop.com/public) follow along. A
// subdomain label other than www (blog.shop.com) is a different host and is left as it is.
func ReplaceDomain(text, old, nw string) string {
	if old == "" || old == nw {
		return text
	}
	isAlnum := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' }
	var b strings.Builder
	i := 0
	lower := strings.ToLower(text)
	if len(lower) != len(text) { // non-ASCII text whose lower-case form has another length: match case-sensitively instead
		lower = text
	}
	for i < len(text) {
		j := strings.Index(lower[i:], old)
		if j < 0 {
			b.WriteString(text[i:])
			break
		}
		a, e := i+j, i+j+len(old)
		okL := a == 0 || !(isAlnum(text[a-1]) || text[a-1] == '-' || text[a-1] == '_')
		if okL && a > 0 && text[a-1] == '.' { // a label in front: only www counts
			okL = a >= 4 && strings.EqualFold(text[a-4:a], "www.") && (a == 4 || !(isAlnum(text[a-5]) || text[a-5] == '-' || text[a-5] == '.'))
		}
		okR := e == len(text) || !(isAlnum(text[e]) || text[e] == '-' || text[e] == '_' || (text[e] == '.' && e+1 < len(text) && isAlnum(text[e+1])))
		if okL && okR {
			b.WriteString(text[i:a])
			b.WriteString(nw)
		} else {
			b.WriteString(text[i:e])
		}
		i = e
	}
	return b.String()
}

func (DryRun) Move(_ string, op MoveOp) (MoveResult, error) {
	if op.Op == "preflight" {
		return MoveResult{Kind: "static", Blockers: []string{}, Warnings: []string{}}, nil
	}
	return MoveResult{}, fmt.Errorf("dry-run modunda site taşınamaz (-agent-socket verin)")
}
