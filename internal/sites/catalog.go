package sites

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Uygulama kataloğu (bkz. docs/uygulama-katalogu.md): panelin kodunda sabit, elle seçilmiş birkaç uygulama.
// Kullanıcı bir adres, paket adı ya da komut veremez; yalnızca katalogdaki bir kimliği, alan adını ve birkaç
// doğrulanmış seçeneği seçer. İndirme kaynağı üç türden biridir:
//
//	archive   sabitlenmiş https adresi + sha256 (indirilen dosyanın özeti uyuşmazsa hiçbir şey kurulmaz)
//	composer  Packagist'teki resmi paket, TAM sürümle (sha256 sabitlenmez: Composer'ın kendi denetimine güvenilir)
//	embedded  panelin içinde gömülü şablon (ağ erişimi yok)

// Katalog kaynak türleri.
const (
	SrcArchive  = "archive"
	SrcComposer = "composer"
	SrcEmbedded = "embedded"
)

// Kurulum sonrası adım türü: kullanıcının sıradaki işi ne.
const (
	SetupAutoconfig = "autoconfig" // uygulamanın kendi kurulumu otomatik tamamlanır (yönetici bilgileri panelde bir kez gösterilir)
	SetupWeb        = "web"        // kurulum sihirbazı tarayıcıda elle tamamlanır (veritabanı bilgisi gösterilir)
	SetupArtisan    = "artisan"    // panel her şeyi kurar, uygulama çalışır durumdadır
	SetupNone       = "none"       // statik şablon
)

// CatalogSource: bir girişin nereden geldiği.
type CatalogSource struct {
	Type     string `json:"type"`
	URL      string `json:"url,omitempty"`       // archive: sabitlenmiş https adresi
	SHA256   string `json:"sha256,omitempty"`    // archive: beklenen özet (küçük harf hex)
	StripDir string `json:"strip_dir,omitempty"` // archive: arşivin tek üst klasörü (içeriği siteye taşınır)
	MaxMB    int    `json:"max_mb,omitempty"`    // archive: indirme üst sınırı
	Package  string `json:"package,omitempty"`   // composer: satıcı/paket
	Version  string `json:"version,omitempty"`   // composer: tam sürüm
	Template string `json:"template,omitempty"`  // embedded: şablon kimliği
}

// CatalogReq: uygulamanın sunucudan istedikleri.
type CatalogReq struct {
	PHPMin   string   `json:"php_min,omitempty"`  // "8.3": PHP gerektirmiyorsa boş
	PHPExt   []string `json:"php_ext,omitempty"`  // `php -m` modül adları (küçük harf)
	Database bool     `json:"database"`           // MariaDB veritabanı + kullanıcı panelce otomatik açılır
	Composer bool     `json:"composer,omitempty"` // sunucuda composer kurulu olmalı
	Unzip    bool     `json:"unzip,omitempty"`    // unzip komutu kurulu olmalı
	DiskMB   int      `json:"disk_mb,omitempty"`  // kurulum için gereken boş disk (tahmin)
}

// CatalogEntry: kurulabilir bir uygulama.
type CatalogEntry struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Type        string        `json:"type"`      // kullanıcıya gösterilen tür: "PHP uygulaması", "Çatı iskeleti", "Statik site"
	SiteKind    string        `json:"site_kind"` // kurulumdan sonra panelde oluşan site türü: php | static
	Version     string        `json:"version"`
	Homepage    string        `json:"homepage,omitempty"`
	Source      CatalogSource `json:"source"`
	Requires    CatalogReq    `json:"requires"`
	Setup       string        `json:"setup"`
	DocRoot     string        `json:"doc_root,omitempty"` // public klasörüne göre belge kökü ("" ya da "public")
	Notes       []string      `json:"notes,omitempty"`    // kurulum sonrası bilinmesi gerekenler
	Limits      []string      `json:"limits,omitempty"`   // uygulamaya özgü kısıtlamalar (yedek vb.)
}

// phpLimits: katalogdan kurulan PHP sitelerinin ortak sınırları. Panelin site özellikleri WordPress ve statik
// site türlerine göre yazıldı; "php" türü yalnızca kurulum, silme, alan adı, SSL, SFTP ve çalışma süresi izlemeyi alır.
var phpLimits = []string{
	"Bu site türü için panel yedeği yok (otomatik ya da elle); veriyi kendiniz yedekleyin.",
	"Askıya alma, kaynak sınırları, zamanlı görev ekranı, dosya yöneticisi ve WordPress araçları bu sitelerde çalışmaz.",
}

var catalog = []CatalogEntry{
	{
		ID: "nextcloud", Name: "Nextcloud", Type: "PHP uygulaması", SiteKind: "php", Version: "35.0.3",
		Description: "Kendi sunucunuzda dosya senkronizasyonu, paylaşım, takvim ve kişiler.",
		Homepage:    "https://nextcloud.com",
		Source: CatalogSource{Type: SrcArchive, URL: "https://download.nextcloud.com/server/releases/nextcloud-35.0.3.zip",
			SHA256: "d4c926f3523fb3ef9bb89ee78111d5305ffa400d03b346c2a7b0308f7db1e222", StripDir: "nextcloud", MaxMB: 450},
		Requires: CatalogReq{PHPMin: "8.3", Database: true, Unzip: true, DiskMB: 2500,
			PHPExt: []string{"ctype", "curl", "dom", "fileinfo", "gd", "libxml", "mbstring", "openssl", "pdo_mysql", "posix", "session", "simplexml", "xml", "xmlreader", "xmlwriter", "zip", "zlib"}},
		Setup: SetupAutoconfig,
		Notes: []string{
			"Yönetici hesabı ve parolası kurulumdan sonra bir kez gösterilir; ilk ziyarette Nextcloud kurulumunu kendisi bitirir (config/autoconfig.php).",
			"Veri klasörü sitenin public klasörünün dışındadır (data).",
			"Arka plan işleri için her 5 dakikada bir cron.php çalıştıran bir cron kaydı eklenir; Nextcloud Yönetim > Temel ayarlar'dan 'Cron' seçilmelidir.",
		},
		Limits: phpLimits,
	},
	{
		ID: "matomo", Name: "Matomo", Type: "PHP uygulaması", SiteKind: "php", Version: "6.0.0",
		Description: "Kendi sunucunuzda web analitiği (Google Analytics alternatifi).",
		Homepage:    "https://matomo.org",
		Source: CatalogSource{Type: SrcArchive, URL: "https://builds.matomo.org/matomo-6.0.0.zip",
			SHA256: "f3ce55a493a2526acfa53211d99ac5539eeec0ec52188f7940ebc5377dadf19a", StripDir: "matomo", MaxMB: 80},
		Requires: CatalogReq{PHPMin: "8.1", Database: true, Unzip: true, DiskMB: 400,
			PHPExt: []string{"curl", "gd", "mbstring", "pdo_mysql", "xml"}},
		Setup: SetupWeb,
		Notes: []string{
			"Kurulum sihirbazı tarayıcıda siz tamamlarsınız: veritabanı bilgilerini panelin gösterdiği değerlerle girin, yönetici hesabını siz belirlersiniz.",
			"Sihirbaz bitene kadar adrese ilk giren kişi yönetici hesabını oluşturabilir: kurulumdan hemen sonra tamamlayın.",
		},
		Limits: phpLimits,
	},
	{
		ID: "laravel", Name: "Laravel iskeleti", Type: "Çatı iskeleti", SiteKind: "php", Version: "13.11.0",
		Description: "Resmi laravel/laravel iskeleti; veritabanı, anahtar ve ilk geçişler hazır, belge kökü public/ klasörü.",
		Homepage:    "https://laravel.com",
		Source:      CatalogSource{Type: SrcComposer, Package: "laravel/laravel", Version: "13.11.0"},
		Requires: CatalogReq{PHPMin: "8.3", Database: true, Composer: true, Unzip: true, DiskMB: 600,
			PHPExt: []string{"ctype", "curl", "dom", "fileinfo", "mbstring", "openssl", "pdo_mysql", "tokenizer", "xml"}},
		Setup:   SetupArtisan,
		DocRoot: "public",
		Notes: []string{
			"Proje public klasörüne kurulur; Caddy yalnızca public/public klasörünü sunar (.env, vendor ve kaynak kodu sunulmaz).",
			"Kodunuzu SFTP ile yükleyin; .env dosyasında veritabanı bağlantısı hazırdır (APP_ENV=production, APP_DEBUG=false).",
		},
		Limits: append([]string{"Bağımlılıklar composer.lock olmadan, iskeletin sürüm aralıklarından kurulum gününde çözülür; sha256 sabitlenmez."}, phpLimits...),
	},
	{
		ID: "static-landing", Name: "Tanıtım sayfası", Type: "Statik site", SiteKind: "static", Version: "1",
		Description: "Tek sayfalık, mobil uyumlu tanıtım şablonu: başlık, özellikler ve iletişim bölümü. Panel içinde gömülü, ağ erişimi gerekmez.",
		Source:      CatalogSource{Type: SrcEmbedded, Template: "landing"},
		Requires:    CatalogReq{DiskMB: 5},
		Setup:       SetupNone,
		Notes:       []string{"Metinleri panelden Dosyalar bölümüyle ya da SFTP ile public/index.html dosyasında değiştirin."},
	},
	{
		ID: "static-soon", Name: "Yakında sayfası", Type: "Statik site", SiteKind: "static", Version: "1",
		Description: "Site hazırlanırken gösterilecek sade 'Yakında' sayfası (arama motorlarına kapalı). Panel içinde gömülü, ağ erişimi gerekmez.",
		Source:      CatalogSource{Type: SrcEmbedded, Template: "soon"},
		Requires:    CatalogReq{DiskMB: 5},
		Setup:       SetupNone,
		Notes:       []string{"Site yayına hazır olunca public klasörünü kendi dosyalarınızla değiştirin."},
	},
}

// Catalog: tüm girişler (kopya; çağıran değiştiremez).
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, len(catalog))
	copy(out, catalog)
	return out
}

// CatalogByID: kimlikle giriş.
func CatalogByID(id string) (CatalogEntry, bool) {
	for _, e := range catalog {
		if e.ID == id {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

var (
	catalogIDRe   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	catalogTitle  = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,59}$`)
	catalogAdmin  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$`)
	catalogSHARe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	catalogPkgRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*/[a-z0-9][a-z0-9_.-]*$`)
	catalogVerRe  = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)
	catalogTplRe  = regexp.MustCompile(`^[a-z]+$`)
	catalogExtRe  = regexp.MustCompile(`^[a-z0-9_]+$`)
	catalogDirRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,60}$`)
	catalogHostRe = regexp.MustCompile(`^https://[a-z0-9.-]+(:[0-9]{1,5})?/[A-Za-z0-9._~/+-]+$`)
)

// ValidCatalogID: kimlik biçimi (bilinen bir kimlik demek değildir).
func ValidCatalogID(id string) bool { return catalogIDRe.MatchString(id) }

// CheckCatalog katalogun kendi tutarlılığını doğrular (birim testi çağırır): sabitlenmemiş kaynak, bozuk özet ya da
// benzersiz olmayan kimlik panelin açılışında değil test sırasında yakalanır.
func CheckCatalog() error {
	seen := map[string]bool{}
	for _, e := range catalog {
		if !catalogIDRe.MatchString(e.ID) || seen[e.ID] {
			return fmt.Errorf("%s: kimlik geçersiz ya da yinelenen", e.ID)
		}
		seen[e.ID] = true
		if e.Name == "" || e.Description == "" || e.Type == "" || e.Version == "" {
			return fmt.Errorf("%s: ad, açıklama, tür ve sürüm zorunlu", e.ID)
		}
		if e.SiteKind != "php" && e.SiteKind != "static" {
			return fmt.Errorf("%s: site türü php ya da static olmalı", e.ID)
		}
		s := e.Source
		switch s.Type {
		case SrcArchive:
			if !catalogHostRe.MatchString(s.URL) || strings.Contains(s.URL, "..") || strings.Contains(s.URL, "latest") {
				return fmt.Errorf("%s: arşiv adresi sabitlenmiş bir https adresi olmalı ('latest' yok)", e.ID)
			}
			if !catalogSHARe.MatchString(s.SHA256) {
				return fmt.Errorf("%s: sha256 64 haneli küçük harf hex olmalı", e.ID)
			}
			if s.MaxMB < 1 || s.MaxMB > 2048 || !catalogDirRe.MatchString(s.StripDir) {
				return fmt.Errorf("%s: arşiv sınırı ya da üst klasör geçersiz", e.ID)
			}
			if !strings.HasSuffix(s.URL, ".zip") {
				return fmt.Errorf("%s: yalnızca .zip arşivleri desteklenir", e.ID)
			}
		case SrcComposer:
			if !catalogPkgRe.MatchString(s.Package) || !catalogVerRe.MatchString(s.Version) {
				return fmt.Errorf("%s: composer paketi satıcı/paket ve tam sürüm olmalı", e.ID)
			}
			if !e.Requires.Composer {
				return fmt.Errorf("%s: composer kaynağı için Requires.Composer açık olmalı", e.ID)
			}
		case SrcEmbedded:
			if !catalogTplRe.MatchString(s.Template) || s.URL != "" {
				return fmt.Errorf("%s: gömülü şablon kimliği geçersiz", e.ID)
			}
			if e.SiteKind != "static" {
				return fmt.Errorf("%s: gömülü şablon yalnızca statik site olabilir", e.ID)
			}
		default:
			return fmt.Errorf("%s: bilinmeyen kaynak türü", e.ID)
		}
		if e.SiteKind == "php" && (e.Requires.PHPMin == "" || !phpVersionRe.MatchString(e.Requires.PHPMin) || !e.Requires.Database) {
			return fmt.Errorf("%s: php sitesi için PHP sürümü ve veritabanı gerekli", e.ID)
		}
		for _, x := range e.Requires.PHPExt {
			if !catalogExtRe.MatchString(x) {
				return fmt.Errorf("%s: PHP eklenti adı geçersiz: %s", e.ID, x)
			}
		}
		switch e.Setup {
		case SetupAutoconfig, SetupWeb, SetupArtisan, SetupNone:
		default:
			return fmt.Errorf("%s: kurulum sonrası adım geçersiz", e.ID)
		}
		if e.DocRoot != "" && e.DocRoot != "public" {
			return fmt.Errorf("%s: belge kökü yalnızca public olabilir", e.ID)
		}
	}
	return nil
}

// CatalogInput: kullanıcının seçebildikleri (hepsi doğrulanır; hiçbiri komut satırına ham gitmez).
type CatalogInput struct {
	Domain     string
	PHPVersion string // boş = uygun en iyi sürüm
	Title      string // site/uygulama adı (boş = alan adı)
	AdminUser  string // yalnızca Setup=autoconfig olanlarda (boş = "admin")
}

// ValidateCatalogInput girdiyi doğrular ve normalleştirir (alan adı küçük harfe çevrilir).
func ValidateCatalogInput(e CatalogEntry, in CatalogInput) (CatalogInput, error) {
	d, err := ValidateDomain(in.Domain)
	if err != nil {
		return in, err
	}
	in.Domain = d
	in.Title = strings.TrimSpace(in.Title)
	if in.Title != "" && !catalogTitle.MatchString(in.Title) {
		return in, fmt.Errorf("başlık 1-60 karakter olmalı (harf, rakam, boşluk, . _ -)")
	}
	if in.PHPVersion != "" {
		if e.Requires.PHPMin == "" {
			return in, fmt.Errorf("%s PHP kullanmaz; PHP sürümü seçilemez", e.Name)
		}
		if !phpVersionRe.MatchString(in.PHPVersion) {
			return in, fmt.Errorf("geçersiz PHP sürümü")
		}
		if phpLess(in.PHPVersion, e.Requires.PHPMin) {
			return in, fmt.Errorf("%s için en az PHP %s gerekir", e.Name, e.Requires.PHPMin)
		}
	}
	if in.AdminUser != "" {
		if e.Setup != SetupAutoconfig {
			return in, fmt.Errorf("%s için yönetici adı seçilemez", e.Name)
		}
		if !catalogAdmin.MatchString(in.AdminUser) {
			return in, fmt.Errorf("yönetici adı 3-32 karakter olmalı (harf, rakam, . _ -)")
		}
	}
	return in, nil
}

// phpLess: "8.2" < "8.10" gibi sayısal karşılaştırma.
func phpLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 2; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// CatalogEnv: ajanın sunucudan okuduğu, kurulabilirliği belirleyen bilgiler.
type CatalogEnv struct {
	PHPDefault string              `json:"php_default,omitempty"`
	Modules    map[string][]string `json:"modules,omitempty"` // kurulu PHP sürümü -> `php -m` modülleri (küçük harf)
	Composer   bool                `json:"composer"`
	Unzip      bool                `json:"unzip"`
	DiskFreeMB int                 `json:"disk_free_mb,omitempty"` // 0 = bilinmiyor
}

// PHPVersions: kurulu sürümler, en yeniden eskiye.
func (v CatalogEnv) PHPVersions() []string {
	out := make([]string, 0, len(v.Modules))
	for k := range v.Modules {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return phpLess(out[j], out[i]) })
	return out
}

// CatalogFit: bir girişin bu sunucuya uyup uymadığı.
type CatalogFit struct {
	PHP      []string `json:"php_versions,omitempty"` // uygun (sürüm yeterli ve eklentiler tam) sürümler, en yeniden eskiye
	Default  string   `json:"php_default,omitempty"`  // seçilecek sürüm (boş bırakılırsa)
	Blockers []string `json:"blockers"`
}

// Fit girişin gereksinimlerini sunucu bilgisiyle karşılaştırır. env bilinmiyorsa (nil modules, dry-run) hiçbir
// engel üretilmez: kesin denetimi ajan kurulum başında yeniden yapar.
func (e CatalogEntry) Fit(env CatalogEnv, known bool) CatalogFit {
	f := CatalogFit{Blockers: []string{}}
	if !known {
		return f
	}
	r := e.Requires
	if r.PHPMin != "" {
		var missingFor []string
		for _, v := range env.PHPVersions() {
			if phpLess(v, r.PHPMin) {
				continue
			}
			have := map[string]bool{}
			for _, m := range env.Modules[v] {
				have[m] = true
			}
			var miss []string
			for _, x := range r.PHPExt {
				if !have[x] {
					miss = append(miss, x)
				}
			}
			if len(miss) == 0 {
				f.PHP = append(f.PHP, v)
			} else {
				missingFor = append(missingFor, "PHP "+v+" için eksik eklentiler: "+strings.Join(miss, ", "))
			}
		}
		if len(f.PHP) == 0 {
			if len(missingFor) > 0 {
				f.Blockers = append(f.Blockers, missingFor...)
			} else {
				f.Blockers = append(f.Blockers, "PHP "+r.PHPMin+" ya da üstü kurulu değil (PHP yöneticisi ekranından kurun; Debian'da yalnızca Debian'ın kendi deposundaki PHP sürümleri kurulabilir)")
			}
		} else {
			f.Default = f.PHP[0]
			for _, v := range f.PHP {
				if v == env.PHPDefault {
					f.Default = v
				}
			}
		}
	}
	if r.Composer && !env.Composer {
		f.Blockers = append(f.Blockers, "composer sunucuda kurulu değil")
	}
	if r.Unzip && !env.Unzip {
		f.Blockers = append(f.Blockers, "unzip sunucuda kurulu değil")
	}
	if r.DiskMB > 0 && env.DiskFreeMB > 0 && env.DiskFreeMB < r.DiskMB {
		f.Blockers = append(f.Blockers, fmt.Sprintf("boş disk yetersiz (%d MB var, yaklaşık %d MB gerekir)", env.DiskFreeMB, r.DiskMB))
	}
	return f
}

// CatalogPlan: kurulumun yapacağı adımlar (önizleme; hiçbir şey değişmez).
func CatalogPlan(e CatalogEntry) []string {
	var p []string
	switch e.Source.Type {
	case SrcArchive:
		p = append(p, fmt.Sprintf("%s indirilir ve sha256 doğrulanır (%s)", e.Source.URL, e.Source.SHA256[:12]+"…"))
	case SrcComposer:
		p = append(p, fmt.Sprintf("composer ile %s %s kurulur", e.Source.Package, e.Source.Version))
	case SrcEmbedded:
		p = append(p, "gömülü şablon dosyaları yazılır")
	}
	p = append(p, "sistem kullanıcısı ve dizin oluşturulur")
	if e.SiteKind == "php" {
		p = append(p, "PHP-FPM havuzu oluşturulur")
		if e.Requires.Database {
			p = append(p, "veritabanı ve kullanıcı otomatik oluşturulur (parola rastgele)")
		}
	}
	p = append(p, "Caddy sanal host'u yazılır, SSL otomatik alınır", "site panelin Siteler listesine eklenir")
	return p
}

// CatalogInstall: katalogdan kurulumun ajan sonucu.
type CatalogInstall struct {
	App         string            `json:"app"`
	Version     string            `json:"version"`
	SiteKind    string            `json:"site_kind"`
	URL         string            `json:"url"`
	PHPVersion  string            `json:"php_version,omitempty"`
	Credentials map[string]string `json:"credentials,omitempty"` // yalnızca bir kez gösterilir, panelde saklanmaz
	Next        []string          `json:"next,omitempty"`
}

// Ajan hataları panele soket üzerinden düz metin olarak gelir. Kurulum hiçbir şeyi değiştirmeden reddedildiğinde
// (alan adı başka yerde kullanılıyor, sunucu uygun değil) metne bir işaret eklenir; panel bunu durum koduna
// (409/400) çevirir ve işareti kullanıcıya göstermeden atar. İşaretsiz hata 500'dür.
const (
	catalogConflictTag = "[katalog:409] "
	catalogRefusedTag  = "[katalog:400] "
)

// CatalogConflictf: alan adı çakışması (409).
func CatalogConflictf(format string, a ...any) error {
	return fmt.Errorf(catalogConflictTag+format, a...)
}

// CatalogRefusedf: ön denetimde reddedilen istek (400); sunucuda hiçbir şey değişmemiştir.
func CatalogRefusedf(format string, a ...any) error {
	return fmt.Errorf(catalogRefusedTag+format, a...)
}

// CatalogErrStatus: ajan hatasının HTTP durum kodu ve işaretsiz metni.
func CatalogErrStatus(err error) (int, string) {
	m := err.Error()
	for tag, code := range map[string]int{catalogConflictTag: 409, catalogRefusedTag: 400} {
		if i := strings.Index(m, tag); i >= 0 {
			return code, m[:i] + m[i+len(tag):]
		}
	}
	return 500, m
}
