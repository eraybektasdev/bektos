package sites

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// WordPress Toolkit genişletmeleri (yalnız WordPress siteleri): wordpress.org'da eklenti/tema arama ve kurma,
// WordPress kullanıcı yönetimi (liste, parola sıfırlama, rol), serialize güvenli arama-değiştirme ve güncelleme
// politikası çalıştırma. Hepsi tiplenmiş işlemlerdir; serbest wp-cli komutu ya da SQL çalıştırılmaz.

// WPKitOp is one typed action.
//
//	search          Kind (plugin|theme), Query, Page
//	install         Kind, Slug, Version (optional), Activate
//	users           (list the users and the roles that exist)
//	user_password   UserID (a new random password is generated; sessions are closed)
//	user_role       UserID, Role
//	replace         Pairs, DryRun, Precise (database search-replace; every serialized value is rewritten safely)
//	policy_run      Core (off|minor|all), Plugins, Themes (update what the policy covers, backup first, roll back on failure)
type WPKitOp struct {
	Op       string          `json:"op"`
	Kind     string          `json:"kind,omitempty"`
	Query    string          `json:"query,omitempty"`
	Page     int             `json:"page,omitempty"`
	Slug     string          `json:"slug,omitempty"`
	Version  string          `json:"version,omitempty"`
	Activate bool            `json:"activate,omitempty"`
	UserID   int             `json:"user_id,omitempty"`
	Role     string          `json:"role,omitempty"`
	Pairs    []WPReplacePair `json:"pairs,omitempty"`
	DryRun   bool            `json:"dry_run,omitempty"`
	Precise  bool            `json:"precise,omitempty"`
	Core     string          `json:"core,omitempty"`
	Plugins  bool            `json:"plugins,omitempty"`
	Themes   bool            `json:"themes,omitempty"`
}

// WPReplacePair is one search/replace pair (plain text, never a regular expression).
type WPReplacePair struct {
	Search  string `json:"search"`
	Replace string `json:"replace"`
}

// WPFound is one wordpress.org search hit. Installed/Status tell whether the site already has it.
type WPFound struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Rating      int    `json:"rating"` // 0-100
	NumRatings  int    `json:"num_ratings"`
	Installs    int    `json:"active_installs,omitempty"` // plugins only
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	Installed   bool   `json:"installed"`
	Status      string `json:"status,omitempty"` // active | inactive | ... when installed
}

// WPUser is one WordPress account (the password hash is never read).
type WPUser struct {
	ID         int      `json:"id"`
	Login      string   `json:"login"`
	Email      string   `json:"email"`
	Name       string   `json:"name"`
	Roles      []string `json:"roles"`
	Registered string   `json:"registered,omitempty"`
}

// WPReplaceRow is one table/column of the search-replace report.
type WPReplaceRow struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	Count  int    `json:"count"`
	Type   string `json:"type,omitempty"` // SQL | PHP (PHP: serialized data is unserialized, changed and re-serialized)
}

// WPReplaceReport is what a search-replace changed (or would change, for a dry run).
type WPReplaceReport struct {
	DryRun    bool           `json:"dry_run"`
	Total     int            `json:"total"`
	Rows      []WPReplaceRow `json:"rows"`
	Truncated bool           `json:"truncated,omitempty"`
}

// WPKitResult is the answer of a WPKitOp. Password is set only by user_password and is never stored.
type WPKitResult struct {
	Items    []WPFound        `json:"items,omitempty"`
	HasMore  bool             `json:"has_more,omitempty"`
	Users    []WPUser         `json:"users,omitempty"`
	Total    int              `json:"total,omitempty"`
	Roles    []string         `json:"roles,omitempty"`
	Password string           `json:"password,omitempty"`
	Login    string           `json:"login,omitempty"`
	Replace  *WPReplaceReport `json:"replace,omitempty"`
	Nothing  bool             `json:"nothing,omitempty"` // policy_run: no update was pending, nothing was touched
	Steps    []string         `json:"steps,omitempty"`
}

const (
	MaxWPQuery      = 100
	MaxWPPairs      = 5
	MaxWPReplace    = 500
	MinWPSearch     = 4
	MaxWPUsers      = 200
	WPSearchPerPage = 12
)

var WPKitOps = map[string]bool{"search": true, "install": true, "users": true, "user_password": true, "user_role": true, "replace": true, "policy_run": true}

var (
	wpOrgSlugRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
	wpkitVersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z.-]{0,29}$`)
	wpRoleRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
)

// ValidWPOrgSlug is the only form a wordpress.org plugin/theme slug may take before it is handed to wp-cli: no dots,
// slashes or colons, so an URL, a zip path or an option can never pass for a slug.
func ValidWPOrgSlug(s string) bool { return wpOrgSlugRe.MatchString(s) }

// ValidWPRole: the shape of a role name; the agent also checks it against the roles the site really has.
func ValidWPRole(s string) bool { return wpRoleRe.MatchString(s) }

// WPCoreModes are the update policy choices for WordPress core.
var WPCoreModes = map[string]bool{"off": true, "minor": true, "all": true}

func plainText(s string, max int, what string, allowEmpty bool) error {
	if s == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("%s boş olamaz", what)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s geçerli metin değil", what)
	}
	if utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%s en fazla %d karakter olabilir", what, max)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s denetim karakteri içeremez", what)
		}
	}
	if strings.HasPrefix(s, "-") {
		return fmt.Errorf("%s \"-\" ile başlayamaz", what)
	}
	return nil
}

// ValidateWPReplace checks the pairs of a search-replace. domain is the site's own address: replacing it with something
// else would move the site away from itself (the site would stop answering under its own name), so it is refused.
func ValidateWPReplace(pairs []WPReplacePair, domain string) error {
	if len(pairs) == 0 {
		return fmt.Errorf("en az bir değiştirme çifti gerekli")
	}
	if len(pairs) > MaxWPPairs {
		return fmt.Errorf("en fazla %d değiştirme çifti verilebilir", MaxWPPairs)
	}
	seen := map[string]bool{}
	for _, p := range pairs {
		if err := plainText(p.Search, MaxWPReplace, "aranan metin", false); err != nil {
			return err
		}
		if utf8.RuneCountInString(p.Search) < MinWPSearch {
			return fmt.Errorf("aranan metin en az %d karakter olmalı (çok kısa bir metin sitenin her yerini bozar)", MinWPSearch)
		}
		if strings.TrimSpace(p.Search) == "" {
			return fmt.Errorf("aranan metin yalnız boşluktan oluşamaz")
		}
		if err := plainText(p.Replace, MaxWPReplace, "yeni metin", true); err != nil {
			return err
		}
		if p.Search == p.Replace {
			return fmt.Errorf("aranan ve yeni metin aynı")
		}
		if seen[p.Search] {
			return fmt.Errorf("aynı metin iki kez aranamaz")
		}
		seen[p.Search] = true
		d := strings.ToLower(domain)
		if d != "" && strings.Contains(strings.ToLower(p.Search), d) && !strings.Contains(strings.ToLower(p.Replace), d) {
			return fmt.Errorf("sitenin kendi alan adı (%s) başka bir adresle değiştirilemez: site kendi adresinde çalışmaz olur. Başka alan adında bir kopya için önce siteyi klonlayın, adresleri o kopyada değiştirin", domain)
		}
	}
	return nil
}

// ValidateWPKitOp checks every field the operation uses. The agent calls it again: it never trusts its caller.
func ValidateWPKitOp(op WPKitOp, domain string) error {
	if !WPKitOps[op.Op] {
		return fmt.Errorf("bilinmeyen işlem")
	}
	switch op.Op {
	case "search":
		if op.Kind != "plugin" && op.Kind != "theme" {
			return fmt.Errorf("tür plugin ya da theme olmalı")
		}
		if err := plainText(strings.TrimSpace(op.Query), MaxWPQuery, "arama sözcüğü", false); err != nil {
			return err
		}
		if utf8.RuneCountInString(strings.TrimSpace(op.Query)) < 2 {
			return fmt.Errorf("arama sözcüğü en az 2 karakter olmalı")
		}
		if op.Page < 0 || op.Page > 50 {
			return fmt.Errorf("geçersiz sayfa")
		}
	case "install":
		if op.Kind != "plugin" && op.Kind != "theme" {
			return fmt.Errorf("tür plugin ya da theme olmalı")
		}
		if !ValidWPOrgSlug(op.Slug) {
			return fmt.Errorf("geçersiz eklenti/tema adı (yalnız wordpress.org adı: küçük harf, rakam, tire)")
		}
		if op.Version != "" && !wpkitVersionRe.MatchString(op.Version) {
			return fmt.Errorf("geçersiz sürüm")
		}
	case "user_password", "user_role":
		if op.UserID < 1 || op.UserID > 1<<31-1 {
			return fmt.Errorf("geçersiz kullanıcı")
		}
		if op.Op == "user_role" && !ValidWPRole(op.Role) {
			return fmt.Errorf("geçersiz rol")
		}
	case "replace":
		return ValidateWPReplace(op.Pairs, domain)
	case "policy_run":
		if !WPCoreModes[op.Core] {
			return fmt.Errorf("çekirdek ayarı off, minor ya da all olmalı")
		}
		if op.Core == "off" && !op.Plugins && !op.Themes {
			return fmt.Errorf("güncellenecek bir şey seçilmedi")
		}
	}
	return nil
}
