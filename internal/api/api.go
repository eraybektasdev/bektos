// Package api exposes the panel's REST API (the single source of truth for UI and agents).
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/system"
	"github.com/bektos/bektos/internal/vuln"
)

const (
	cookieName = "bektos_session"
	sessionTTL = 24 * time.Hour
)

type Server struct {
	st       *store.Store
	prov     sites.Provisioner
	mu       sync.Mutex
	createMu sync.Mutex
	userMu   sync.Mutex // kullanıcı rol/askı/silme işlemlerini sıralar: "son yönetici" denetimi yarışmasın
	mon      monitorState
	failMu   sync.Mutex             // fails'i korur (s.mu'dan ayrı: setup s.mu'yu bcrypt boyunca tutar)
	fails    map[string][]time.Time // başarısız deneme kayıtları: "ip:<adres|/64>" ve "user:<ad>" anahtarları (authguard.go)
	tokDeny  map[string]time.Time   // reddedilen token isteklerinin denetim kaydı kısıtı (s.mu ile korunur)
	rsDeny   map[string]*denyBucket // reddedilen bayi isteklerinin denetim kaydı kısıtı, bayi başına (s.mu ile korunur)
	rsMaking map[int64]int          // bayi başına süren site kurulumu sayısı (userMu ile korunur)
	// Secure cookie flag; true when served over HTTPS.
	SecureCookies bool
	// TrustProxy: take the client IP from X-Forwarded-For when the peer is loopback (Caddy in front).
	TrustProxy bool
	// ProxySecret: Caddy'nin "header_up X-Bektos-Proxy" ile eklediği paylaşılan sır. Boşsa X-Forwarded-For
	// hiçbir zaman okunmaz (TrustProxy açık olsa bile): loopback'e bağlanan her yerel süreç vekil sayılmasın.
	ProxySecret string
	// SetupTokenFile: tek kullanımlık ilk kurulum belirtecinin dosyası. Ayarlıysa POST /setup belirteç ister,
	// ilk yönetici oluşunca dosya silinir. paneld her zaman ayarlar; boş yalnız gömülü kullanım/testler içindir.
	SetupTokenFile string
	// PanelPort: TCP port the panel itself listens on when it is reachable from outside (0 = loopback only).
	notifyAllowLocal bool           // tests only
	notifyWG         sync.WaitGroup // arka plan bildirim gönderimleri (testler bekler)
	dedupeMu         sync.Mutex
	dedupeSeen       map[string]time.Time
	watch            watchState
	bkw              bkWatch                                                  // arka plandaki yedek/geri yükleme işlerinin izleyicileri (backupjob.go)
	malWatch         malwareWatch                                             // arka plandaki zararlı yazılım taraması izleyicileri (malware.go)
	cfBase           string                                                   // tests only: Cloudflare API base URL
	dnsMu            sync.Mutex                                               // toplu DNS yazımını sıralar (çift tıklamada yinelenen kayıt olmasın)
	lookupHost       func(ctx context.Context, host string) ([]string, error) // tests only: DNS çözümleyici
	localIPs         func() []net.IP                                          // tests only: sunucunun kendi genel adresleri
	mailLookup       *mailLookups                                             // tests only: e-posta DNS denetimi çözümleyicileri (TXT, MX, PTR)
	ImportDir        string                                                   // where uploaded site archives wait for the agent (default /var/lib/bektos/incoming)
	PanelPort        int
	AutoBackup       bool         // genel varsayılan: zamanlaması olmayan siteler günde bir yedeklenir (arayüz bilgisi)
	self             http.Handler // the full handler, for in-process calls (assistant)
	// Vulnerability feed (WordPress security scans)
	Vuln     *vuln.Holder
	FeedPath string
	FeedURL  string // Wordfence (optional source)
	// BuildFeed builds the bektoswp feed into FeedPath; replaceable in tests.
	BuildFeed func(ctx context.Context, progress func(string)) error

	// Sürüm bildirimi (version.go)
	Version     string // paneld sürümü ("dev" ya da "v0.1.1")
	UpdateCheck bool   // en son sürümü GitHub'dan sor
	VersionURL  string // boşsa DefaultVersionURL (testte değiştirilir)
	verMu       sync.Mutex
	verState    versionState
	healthMu    sync.Mutex // health: ajan yoklamasının kısa süreli önbelleği (kimliksiz uç, ajanı yormasın)
	healthAt    time.Time
	healthOK    bool

	updMu    sync.Mutex
	updating bool
	updMsg   string
	updErr   string
	updAt    time.Time
}

func New(st *store.Store, prov sites.Provisioner) *Server {
	return &Server{st: st, prov: prov, fails: map[string][]time.Time{}, Vuln: &vuln.Holder{}, FeedURL: vuln.DefaultFeedURL}
}

type ctxKey struct{}
type scopeKey struct{}

// tokenSitesKey: site kısıtlı token'ın izinli site kümesi (map[int64]bool, kısıtlıysa nil değil).
type tokenSitesKey struct{}

// tokenKey: isteği yapan token kaydı (yalnızca token ile gelen isteklerde; özel izin matrisini okumak için).
type tokenKey struct{}

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy-password"), bcrypt.DefaultCost)

func (s *Server) Handler() http.Handler {
	mux := &recMux{ServeMux: http.NewServeMux()}
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.Handle("GET /api/v1/version", s.auth(http.HandlerFunc(s.versionInfo)))
	mux.HandleFunc("GET /api/v1/setup", s.setupStatus)
	mux.HandleFunc("POST /api/v1/setup", s.setup)
	mux.HandleFunc("POST /api/v1/login", s.login)
	mux.Handle("POST /api/v1/logout", s.auth(http.HandlerFunc(s.logout)))
	mux.Handle("GET /api/v1/me", s.auth(http.HandlerFunc(s.me)))
	mux.Handle("GET /api/v1/system", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, system.Get()) })))
	mux.Handle("GET /api/v1/sites", s.auth(http.HandlerFunc(s.listSites)))
	mux.Handle("POST /api/v1/sites", s.auth(http.HandlerFunc(s.createSite)))
	mux.Handle("DELETE /api/v1/sites/{id}", s.auth(http.HandlerFunc(s.deleteSite)))
	mux.Handle("POST /api/v1/sites/{id}/deploy", s.auth(http.HandlerFunc(s.deploySite)))
	mux.Handle("GET /api/v1/sites/{id}/logs", s.auth(http.HandlerFunc(s.siteLogs)))
	mux.Handle("GET /api/v1/vuln", s.auth(http.HandlerFunc(s.vulnStatus)))
	mux.Handle("PUT /api/v1/vuln/key", s.auth(s.sessionOnly(http.HandlerFunc(s.vulnSetKey))))
	mux.Handle("POST /api/v1/vuln/update", s.auth(http.HandlerFunc(s.vulnUpdate)))
	mux.Handle("POST /api/v1/sites/{id}/scan", s.auth(http.HandlerFunc(s.scanSite)))
	mux.Handle("GET /api/v1/sites/{id}/scan", s.auth(http.HandlerFunc(s.lastScan)))
	mux.Handle("GET /api/v1/security/scans", s.auth(http.HandlerFunc(s.scanOverview)))
	mux.Handle("GET /api/v1/tokens", s.auth(s.sessionOnly(http.HandlerFunc(s.listTokens))))
	mux.Handle("POST /api/v1/tokens", s.auth(s.sessionOnly(http.HandlerFunc(s.createToken))))
	mux.Handle("GET /api/v1/tokens/resources", s.auth(s.sessionOnly(http.HandlerFunc(s.tokenResources))))
	mux.Handle("PATCH /api/v1/tokens/{id}", s.auth(s.sessionOnly(http.HandlerFunc(s.updateToken))))
	mux.Handle("DELETE /api/v1/tokens/{id}", s.auth(s.sessionOnly(http.HandlerFunc(s.deleteToken))))
	mux.Handle("GET /api/v1/sites/{id}/backups", s.auth(http.HandlerFunc(s.listBackups)))
	mux.Handle("POST /api/v1/sites/{id}/backups", s.auth(http.HandlerFunc(s.createBackup)))
	mux.Handle("POST /api/v1/sites/{id}/backups/{name}/restore", s.auth(http.HandlerFunc(s.restoreBackup)))
	mux.Handle("DELETE /api/v1/sites/{id}/backups/{name}", s.auth(http.HandlerFunc(s.deleteBackup)))
	mux.Handle("GET /api/v1/sites/{id}/backups/job", s.auth(http.HandlerFunc(s.backupJobStatus)))
	mux.Handle("GET /api/v1/sites/{id}/backups/schedule", s.auth(http.HandlerFunc(s.scheduleGet)))
	mux.Handle("PUT /api/v1/sites/{id}/backups/schedule", s.auth(http.HandlerFunc(s.schedulePut)))
	mux.Handle("GET /api/v1/sites/{id}/backups/{name}/files", s.auth(http.HandlerFunc(s.backupFiles)))
	mux.Handle("POST /api/v1/sites/{id}/backups/{name}/restore-path", s.auth(http.HandlerFunc(s.restorePath)))
	mux.Handle("GET /api/v1/sites/{id}/backups/{name}/download", s.auth(s.sessionOnly(http.HandlerFunc(s.downloadBackup))))
	mux.Handle("GET /api/v1/firewall", s.auth(http.HandlerFunc(s.fwStatus)))
	mux.Handle("PUT /api/v1/firewall", s.auth(s.sessionOnly(http.HandlerFunc(s.fwApply))))
	mux.Handle("POST /api/v1/firewall/confirm", s.auth(s.sessionOnly(http.HandlerFunc(s.fwConfirm))))
	mux.Handle("POST /api/v1/firewall/cancel", s.auth(s.sessionOnly(http.HandlerFunc(s.fwCancel))))
	mux.Handle("POST /api/v1/firewall/jail", s.auth(s.sessionOnly(http.HandlerFunc(s.fwJail))))
	mux.Handle("POST /api/v1/firewall/wplogin", s.auth(s.sessionOnly(http.HandlerFunc(s.fwWPLogin))))
	mux.Handle("GET /api/v1/system/metrics", s.auth(http.HandlerFunc(s.metrics)))
	mux.Handle("GET /api/v1/system/usage", s.auth(http.HandlerFunc(s.siteUsage)))
	mux.Handle("GET /api/v1/sites/{id}/php", s.auth(http.HandlerFunc(s.phpInfo)))
	mux.Handle("PUT /api/v1/sites/{id}/php", s.auth(http.HandlerFunc(s.phpSet)))
	mux.Handle("GET /api/v1/sites/{id}/cron", s.auth(http.HandlerFunc(s.cronList)))
	mux.Handle("GET /api/v1/sites/{id}/cron/log", s.auth(http.HandlerFunc(s.cronLog)))
	mux.Handle("POST /api/v1/sites/{id}/cron", s.auth(s.sessionOnly(http.HandlerFunc(s.cronAdd))))
	mux.Handle("DELETE /api/v1/sites/{id}/cron/{jid}", s.auth(s.sessionOnly(http.HandlerFunc(s.cronDelete))))
	mux.Handle("POST /api/v1/sites/{id}/cron/wp", s.auth(s.sessionOnly(http.HandlerFunc(s.cronWP))))
	mux.Handle("GET /api/v1/remote", s.auth(http.HandlerFunc(s.remoteStatus)))
	mux.Handle("GET /api/v1/notify", s.auth(http.HandlerFunc(s.notifyStatus)))
	mux.Handle("PUT /api/v1/notify", s.auth(s.sessionOnly(http.HandlerFunc(s.notifySet))))
	mux.Handle("DELETE /api/v1/notify", s.auth(s.sessionOnly(http.HandlerFunc(s.notifyClear))))
	mux.Handle("POST /api/v1/notify/test", s.auth(s.sessionOnly(http.HandlerFunc(s.notifyTest))))
	mux.Handle("PUT /api/v1/notify/email", s.auth(s.sessionOnly(http.HandlerFunc(s.notifyEmailSet))))
	mux.Handle("DELETE /api/v1/notify/email", s.auth(s.sessionOnly(http.HandlerFunc(s.notifyEmailClear))))
	mux.Handle("PUT /api/v1/notify/prefs", s.auth(s.sessionOnly(http.HandlerFunc(s.notifyPrefsSet))))
	mux.Handle("GET /api/v1/notifications", s.auth(http.HandlerFunc(s.notificationsList)))
	mux.Handle("POST /api/v1/notifications/read", s.auth(s.sessionOnly(http.HandlerFunc(s.notificationsRead))))
	mux.Handle("DELETE /api/v1/notifications", s.auth(s.sessionOnly(http.HandlerFunc(s.notificationsClear))))
	mux.Handle("GET /api/v1/dns", s.auth(http.HandlerFunc(s.dnsStatus)))
	mux.Handle("PUT /api/v1/dns", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsSet))))
	mux.Handle("DELETE /api/v1/dns", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsClear))))
	mux.Handle("GET /api/v1/dns/zones", s.auth(http.HandlerFunc(s.dnsZones)))
	mux.Handle("GET /api/v1/dns/zones/{zone}/records", s.auth(http.HandlerFunc(s.dnsRecords)))
	mux.Handle("POST /api/v1/dns/zones/{zone}/records", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsAdd))))
	mux.Handle("PUT /api/v1/dns/zones/{zone}/records/{id}", s.auth(s.sessionOnly(s.adminOnly(http.HandlerFunc(s.dnsUpdate)))))
	mux.Handle("POST /api/v1/dns/zones/{zone}/bulk", s.auth(s.sessionOnly(s.adminOnly(http.HandlerFunc(s.dnsBulk)))))
	mux.Handle("DELETE /api/v1/dns/zones/{zone}/records/{id}", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsDelete))))
	mux.Handle("GET /api/v1/sites/{id}/dns-check", s.auth(http.HandlerFunc(s.siteDNSCheck)))
	mux.Handle("POST /api/v1/dns/point", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsPoint))))
	mux.Handle("GET /api/v1/mail", s.auth(http.HandlerFunc(s.mailStatus)))
	mux.Handle("POST /api/v1/mail/setup", s.auth(s.sessionOnly(http.HandlerFunc(s.mailSetup))))
	mux.Handle("POST /api/v1/mail/domains", s.auth(s.sessionOnly(http.HandlerFunc(s.mailDomainAdd))))
	mux.Handle("DELETE /api/v1/mail/domains/{domain}", s.auth(s.sessionOnly(http.HandlerFunc(s.mailDomainDel))))
	mux.Handle("POST /api/v1/mail/boxes", s.auth(s.sessionOnly(s.mailBox("box_add"))))
	mux.Handle("PUT /api/v1/mail/boxes", s.auth(s.sessionOnly(s.mailBox("box_pass"))))
	mux.Handle("DELETE /api/v1/mail/boxes/{domain}/{local}", s.auth(s.sessionOnly(http.HandlerFunc(s.mailBoxDel))))
	mux.Handle("POST /api/v1/mail/aliases", s.auth(s.sessionOnly(http.HandlerFunc(s.mailAliasAdd))))
	mux.Handle("DELETE /api/v1/mail/aliases/{domain}/{local}", s.auth(s.sessionOnly(http.HandlerFunc(s.mailAliasDel))))
	mux.Handle("POST /api/v1/mail/webmail", s.auth(s.sessionOnly(s.mailWebmail(true))))
	mux.Handle("DELETE /api/v1/mail/webmail", s.auth(s.sessionOnly(s.mailWebmail(false))))
	mux.Handle("POST /api/v1/mail/dns", s.auth(s.sessionOnly(http.HandlerFunc(s.mailDNS))))
	mux.Handle("GET /api/v1/mail/usage", s.auth(http.HandlerFunc(s.mailUsage)))
	mux.Handle("GET /api/v1/mail/check/{domain}", s.auth(http.HandlerFunc(s.mailDNSCheck)))
	mux.Handle("PUT /api/v1/mail/boxes/quota", s.auth(s.sessionOnly(http.HandlerFunc(s.mailBoxQuota))))
	mux.Handle("POST /api/v1/mail/boxes/reset", s.auth(s.sessionOnly(http.HandlerFunc(s.mailBoxReset))))
	mux.Handle("PUT /api/v1/mail/forwards", s.auth(s.sessionOnly(http.HandlerFunc(s.mailFwdSet))))
	mux.Handle("DELETE /api/v1/mail/forwards/{domain}/{local}", s.auth(s.sessionOnly(http.HandlerFunc(s.mailFwdDel))))
	mux.Handle("PUT /api/v1/mail/autoresponders", s.auth(s.sessionOnly(http.HandlerFunc(s.mailAutoSet))))
	mux.Handle("DELETE /api/v1/mail/autoresponders/{domain}/{local}", s.auth(s.sessionOnly(http.HandlerFunc(s.mailAutoDel))))
	mux.Handle("GET /api/v1/security", s.auth(http.HandlerFunc(s.secStatus)))
	mux.Handle("POST /api/v1/security/waf", s.auth(s.sessionOnly(http.HandlerFunc(s.secWAF))))
	mux.Handle("POST /api/v1/sites/{id}/malware-scan", s.auth(http.HandlerFunc(s.malwareScan)))
	mux.Handle("GET /api/v1/sites/{id}/malware-scan", s.auth(http.HandlerFunc(s.malwareScanStatus)))
	mux.Handle("POST /api/v1/sites/{id}/quarantine", s.auth(s.sessionOnly(http.HandlerFunc(s.quarantineFile))))
	mux.Handle("POST /api/v1/sites/{id}/core-repair", s.auth(s.sessionOnly(http.HandlerFunc(s.coreRepair))))
	mux.Handle("GET /api/v1/wizard/options", s.auth(http.HandlerFunc(s.wizardOptions)))
	mux.Handle("GET /api/v1/sites/{id}/wp", s.auth(http.HandlerFunc(s.wpOverview)))
	mux.Handle("GET /api/v1/sites/{id}/wp/settings", s.auth(http.HandlerFunc(s.wpSettings)))
	mux.Handle("POST /api/v1/sites/{id}/wp/setting", s.auth(s.sessionOnly(http.HandlerFunc(s.wpSetting))))
	mux.Handle("POST /api/v1/sites/{id}/wp/plugin", s.auth(s.sessionOnly(s.wpItem("plugin"))))
	mux.Handle("POST /api/v1/sites/{id}/wp/theme", s.auth(s.sessionOnly(s.wpItem("theme"))))
	mux.Handle("POST /api/v1/sites/{id}/wp/login", s.auth(s.sessionOnly(http.HandlerFunc(s.wpLogin))))
	mux.Handle("GET /api/v1/sites/{id}/wp/search", s.auth(http.HandlerFunc(s.wpSearchGet)))
	mux.Handle("POST /api/v1/sites/{id}/wp/install", s.auth(s.sessionOnly(http.HandlerFunc(s.wpInstallPost))))
	mux.Handle("GET /api/v1/sites/{id}/wp/users", s.auth(http.HandlerFunc(s.wpUsersGet)))
	mux.Handle("POST /api/v1/sites/{id}/wp/users/{uid}/password", s.auth(s.sessionOnly(http.HandlerFunc(s.wpUserPasswordPost))))
	mux.Handle("POST /api/v1/sites/{id}/wp/users/{uid}/role", s.auth(s.sessionOnly(http.HandlerFunc(s.wpUserRolePost))))
	mux.Handle("POST /api/v1/sites/{id}/wp/searchreplace", s.auth(http.HandlerFunc(s.wpReplacePost))) // önizleme token ile de olur; uygulama yalnız oturumla
	mux.Handle("GET /api/v1/sites/{id}/wp/update-policy", s.auth(http.HandlerFunc(s.wpPolicyGet)))
	mux.Handle("PUT /api/v1/sites/{id}/wp/update-policy", s.auth(http.HandlerFunc(s.wpPolicyPut)))
	mux.Handle("POST /api/v1/sites/{id}/wp/update-policy/run", s.auth(http.HandlerFunc(s.wpPolicyRun)))
	mux.Handle("GET /api/v1/wp/update-policy", s.auth(http.HandlerFunc(s.wpPolicyList)))
	mux.Handle("GET /api/v1/uptime", s.auth(http.HandlerFunc(s.uptimeAll)))
	mux.Handle("GET /api/v1/sites/{id}/uptime", s.auth(http.HandlerFunc(s.uptimeSite)))
	mux.Handle("GET /api/v1/sites/{id}/traffic", s.auth(http.HandlerFunc(s.trafficSite)))
	mux.Handle("GET /api/v1/traffic/sites", s.auth(http.HandlerFunc(s.trafficSites)))
	mux.Handle("PUT /api/v1/wp/update-policy", s.auth(s.adminOrToken(s.wpPolicyBulk)))
	mux.Handle("GET /api/v1/sites/{id}/domains", s.auth(s.domainsExt("domains.list")))
	mux.Handle("POST /api/v1/sites/{id}/domains", s.auth(s.sessionOnly(s.adminOnly(s.domainsExt("domains.add")))))
	mux.Handle("DELETE /api/v1/sites/{id}/domains", s.auth(s.sessionOnly(s.adminOnly(s.domainsExt("domains.del")))))
	mux.Handle("POST /api/v1/sites/{id}/suspend", s.auth(s.adminOrToken(s.siteSuspend)))
	mux.Handle("POST /api/v1/sites/{id}/resume", s.auth(s.adminOrToken(s.siteResume)))
	mux.Handle("GET /api/v1/sites/{id}/logs/site", s.auth(http.HandlerFunc(s.siteLogsExt)))
	mux.Handle("GET /api/v1/adminer", s.auth(s.sessionOnly(s.adminOnly(s.adminerStatus))))
	mux.Handle("POST /api/v1/adminer", s.auth(s.sessionOnly(s.adminOnly(s.adminerEnable))))
	mux.Handle("DELETE /api/v1/adminer", s.auth(s.sessionOnly(s.adminOnly(s.adminerDisable))))
	mux.Handle("GET /api/v1/packages", s.auth(http.HandlerFunc(s.packagesList)))
	mux.Handle("POST /api/v1/packages", s.auth(s.sessionOnly(s.adminOnly(s.packagesCreate))))
	mux.Handle("DELETE /api/v1/packages/{pid}", s.auth(s.sessionOnly(s.adminOnly(s.packagesDelete))))
	mux.Handle("PUT /api/v1/users/{uid}/package", s.auth(s.sessionOnly(s.adminOnly(s.userPackage))))
	mux.Handle("POST /api/v1/users/{uid}/impersonate", s.auth(s.sessionOnly(http.HandlerFunc(s.impersonate))))
	mux.Handle("POST /api/v1/impersonate/stop", s.auth(s.sessionOnly(http.HandlerFunc(s.impersonateStop))))
	mux.Handle("GET /api/v1/users", s.auth(s.sessionOnly(http.HandlerFunc(s.listUsers))))
	mux.Handle("POST /api/v1/users", s.auth(s.sessionOnly(http.HandlerFunc(s.createUser))))
	mux.Handle("PUT /api/v1/users/{uid}/sites", s.auth(s.sessionOnly(http.HandlerFunc(s.setUserSites))))
	mux.Handle("DELETE /api/v1/users/{uid}", s.auth(s.sessionOnly(http.HandlerFunc(s.deleteUser))))
	mux.Handle("PATCH /api/v1/users/{uid}", s.auth(s.sessionOnly(s.adminOnly(s.updateUser))))
	mux.Handle("POST /api/v1/users/{uid}/suspend", s.auth(s.sessionOnly(s.adminOnly(s.suspendUser))))
	mux.Handle("POST /api/v1/users/{uid}/resume", s.auth(s.sessionOnly(s.adminOnly(s.resumeUser))))
	mux.Handle("GET /api/v1/users/{uid}/sessions", s.auth(s.sessionOnly(s.adminOnly(s.userSessions))))
	mux.Handle("DELETE /api/v1/users/{uid}/sessions", s.auth(s.sessionOnly(s.adminOnly(s.userSessionsRevokeAll))))
	mux.Handle("DELETE /api/v1/users/{uid}/sessions/{sid}", s.auth(s.sessionOnly(s.adminOnly(s.userSessionRevoke))))
	mux.Handle("GET /api/v1/users/{uid}/logins", s.auth(s.sessionOnly(s.adminOnly(s.userLogins))))
	mux.Handle("GET /api/v1/logins", s.auth(s.sessionOnly(s.adminOnly(s.allLogins))))
	mux.Handle("GET /api/v1/me/sessions", s.auth(s.sessionOnly(http.HandlerFunc(s.mySessions))))
	mux.Handle("DELETE /api/v1/me/sessions", s.auth(s.sessionOnly(http.HandlerFunc(s.mySessionsRevokeOthers))))
	mux.Handle("DELETE /api/v1/me/sessions/{sid}", s.auth(s.sessionOnly(http.HandlerFunc(s.mySessionRevoke))))
	mux.Handle("GET /api/v1/me/logins", s.auth(s.sessionOnly(http.HandlerFunc(s.myLogins))))
	mux.Handle("GET /api/v1/import/files", s.auth(http.HandlerFunc(s.importList)))
	mux.Handle("PUT /api/v1/import/files/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.importUpload))))
	mux.Handle("DELETE /api/v1/import/files/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.importDelete))))
	mux.Handle("POST /api/v1/import", s.auth(s.sessionOnly(http.HandlerFunc(s.importSite))))
	mux.Handle("GET /api/v1/assistant", s.auth(s.sessionOnly(http.HandlerFunc(s.assistantGet))))
	mux.Handle("PUT /api/v1/assistant", s.auth(s.sessionOnly(http.HandlerFunc(s.assistantSet))))
	mux.Handle("DELETE /api/v1/assistant", s.auth(s.sessionOnly(http.HandlerFunc(s.assistantClear))))
	mux.Handle("POST /api/v1/assistant/chat", s.auth(s.sessionOnly(http.HandlerFunc(s.assistantChat))))
	mux.Handle("GET /api/v1/sites/{id}/protect", s.auth(http.HandlerFunc(s.protectList)))
	mux.Handle("POST /api/v1/sites/{id}/protect", s.auth(s.sessionOnly(http.HandlerFunc(s.protectAdd))))
	mux.Handle("DELETE /api/v1/sites/{id}/protect", s.auth(s.sessionOnly(http.HandlerFunc(s.protectRemove))))
	mux.Handle("GET /api/v1/sites/{id}/redirects", s.auth(http.HandlerFunc(s.redirectsGet)))
	mux.Handle("PUT /api/v1/sites/{id}/redirects/rules", s.auth(http.HandlerFunc(s.redirectRuleSet)))
	mux.Handle("DELETE /api/v1/sites/{id}/redirects/rules", s.auth(http.HandlerFunc(s.redirectRuleDel)))
	mux.Handle("PUT /api/v1/sites/{id}/redirects/pages/{code}", s.auth(http.HandlerFunc(s.errorPageSet)))
	mux.Handle("DELETE /api/v1/sites/{id}/redirects/pages/{code}", s.auth(http.HandlerFunc(s.errorPageDel)))
	mux.Handle("PUT /api/v1/sites/{id}/redirects/maintenance", s.auth(http.HandlerFunc(s.maintenancePut)))
	mux.Handle("GET /api/v1/sites/{id}/ipblock", s.auth(http.HandlerFunc(s.ipBlockGet)))
	mux.Handle("POST /api/v1/sites/{id}/ipblock/deny", s.auth(http.HandlerFunc(s.ipBlockDeny)))
	mux.Handle("DELETE /api/v1/sites/{id}/ipblock/deny", s.auth(http.HandlerFunc(s.ipBlockDenyDel)))
	mux.Handle("POST /api/v1/sites/{id}/ipblock/allow", s.auth(http.HandlerFunc(s.ipBlockAllow)))
	mux.Handle("DELETE /api/v1/sites/{id}/ipblock/allow", s.auth(http.HandlerFunc(s.ipBlockAllowDel)))
	mux.Handle("PUT /api/v1/sites/{id}/ipblock/mode", s.auth(http.HandlerFunc(s.ipBlockMode)))
	mux.Handle("PUT /api/v1/sites/{id}/ipblock/hotlink", s.auth(http.HandlerFunc(s.ipBlockHotlink)))
	mux.Handle("GET /api/v1/sites/{id}/hosts", s.auth(http.HandlerFunc(s.hostsGet)))
	mux.Handle("POST /api/v1/sites/{id}/hosts", s.auth(http.HandlerFunc(s.hostsAdd)))
	mux.Handle("PUT /api/v1/sites/{id}/hosts", s.auth(http.HandlerFunc(s.hostsSetRoot)))
	mux.Handle("DELETE /api/v1/sites/{id}/hosts", s.auth(http.HandlerFunc(s.hostsDel)))
	mux.Handle("GET /api/v1/sites/{id}/hook", s.auth(http.HandlerFunc(s.hookStatus)))
	mux.Handle("POST /api/v1/sites/{id}/hook", s.auth(s.sessionOnly(http.HandlerFunc(s.hookEnable))))
	mux.Handle("DELETE /api/v1/sites/{id}/hook", s.auth(s.sessionOnly(http.HandlerFunc(s.hookDisable))))
	mux.HandleFunc("POST /api/v1/hooks/deploy/{id}", s.hookDeploy)
	mux.Handle("GET /api/v1/sites/{id}/limits", s.auth(http.HandlerFunc(s.limitsGet)))
	mux.Handle("PUT /api/v1/sites/{id}/limits", s.auth(s.sessionOnly(http.HandlerFunc(s.limitsSet))))
	mux.Handle("GET /api/v1/traffic", s.auth(http.HandlerFunc(s.trafficGet)))
	mux.Handle("GET /api/v1/services", s.auth(http.HandlerFunc(s.servicesGet)))
	mux.Handle("POST /api/v1/sites/{id}/ssl/retry", s.auth(s.sessionOnly(s.adminOnly(http.HandlerFunc(s.sslRetry)))))
	mux.Handle("GET /api/v1/ssl", s.auth(http.HandlerFunc(s.sslList)))
	mux.Handle("GET /api/v1/updates", s.auth(http.HandlerFunc(s.updList)))
	mux.Handle("POST /api/v1/updates/check", s.auth(s.sessionOnly(http.HandlerFunc(s.updCheck))))
	mux.Handle("POST /api/v1/updates/apply", s.auth(s.sessionOnly(http.HandlerFunc(s.updApply))))
	mux.Handle("GET /api/v1/catalog", s.auth(http.HandlerFunc(s.catalogList)))
	mux.Handle("POST /api/v1/catalog/{id}/install", s.auth(http.HandlerFunc(s.catalogInstall)))
	mux.Handle("GET /api/v1/apps", s.auth(http.HandlerFunc(s.appsList)))
	mux.Handle("POST /api/v1/apps", s.auth(s.sessionOnly(http.HandlerFunc(s.appsInstall))))
	mux.Handle("POST /api/v1/apps/{appid}/start", s.auth(s.sessionOnly(s.appsAction("start"))))
	mux.Handle("POST /api/v1/apps/{appid}/stop", s.auth(s.sessionOnly(s.appsAction("stop"))))
	mux.Handle("POST /api/v1/apps/{appid}/open", s.auth(s.sessionOnly(s.appsAction("open"))))
	mux.Handle("POST /api/v1/apps/{appid}/gate", s.auth(s.sessionOnly(s.appsAction("gate"))))
	mux.Handle("DELETE /api/v1/apps/{appid}", s.auth(s.sessionOnly(s.appsAction("remove"))))
	mux.Handle("GET /api/v1/sites/{id}/cache", s.auth(http.HandlerFunc(s.cacheStatus)))
	mux.Handle("POST /api/v1/sites/{id}/cache", s.auth(s.sessionOnly(http.HandlerFunc(s.cacheEnable))))
	mux.Handle("DELETE /api/v1/sites/{id}/cache", s.auth(s.sessionOnly(http.HandlerFunc(s.cacheDisable))))
	mux.Handle("POST /api/v1/sites/{id}/cache/flush", s.auth(s.sessionOnly(http.HandlerFunc(s.cacheFlush))))
	mux.Handle("GET /api/v1/sites/{id}/db/extra", s.auth(http.HandlerFunc(s.extraDBList)))
	mux.Handle("POST /api/v1/sites/{id}/db/extra", s.auth(s.sessionOnly(http.HandlerFunc(s.extraDBCreate))))
	mux.Handle("POST /api/v1/sites/{id}/db/extra/{name}/password", s.auth(s.sessionOnly(http.HandlerFunc(s.extraDBReset))))
	mux.Handle("DELETE /api/v1/sites/{id}/db/extra/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.extraDBDelete))))
	mux.Handle("GET /api/v1/sites/{id}/sftp", s.auth(http.HandlerFunc(s.sftpStatus)))
	mux.Handle("POST /api/v1/sites/{id}/sftp", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpEnable))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpDisable))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/password", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpReset))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/key", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpSetKey))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp/key", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpClearKey))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/chroot", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpChrootOn))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp/chroot", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpChrootOff))))
	mux.Handle("GET /api/v1/sites/{id}/sftp/accounts", s.auth(http.HandlerFunc(s.sftpxList)))
	mux.Handle("POST /api/v1/sites/{id}/sftp/accounts", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpxAdd))))
	mux.Handle("PUT /api/v1/sites/{id}/sftp/accounts/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpxUpdate))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp/accounts/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpxDelete))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/accounts/{name}/password", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpxPassword))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/accounts/{name}/key", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpxKeySet))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp/accounts/{name}/key", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpxKeyClear))))
	mux.Handle("PUT /api/v1/remote", s.auth(s.sessionOnly(http.HandlerFunc(s.remoteSet))))
	mux.Handle("DELETE /api/v1/remote", s.auth(s.sessionOnly(http.HandlerFunc(s.remoteClear))))
	mux.Handle("POST /api/v1/remote/test", s.auth(http.HandlerFunc(s.remoteTest)))
	mux.Handle("POST /api/v1/2fa/setup", s.auth(s.sessionOnly(http.HandlerFunc(s.twoFASetup))))
	mux.Handle("POST /api/v1/2fa/enable", s.auth(s.sessionOnly(http.HandlerFunc(s.twoFAEnable))))
	mux.Handle("POST /api/v1/2fa/disable", s.auth(s.sessionOnly(http.HandlerFunc(s.twoFADisable))))
	mux.Handle("POST /api/v1/password", s.auth(s.sessionOnly(http.HandlerFunc(s.changePassword))))
	mux.Handle("POST /api/v1/sites/{id}/update", s.auth(http.HandlerFunc(s.updateWP)))
	mux.Handle("GET /api/v1/sites/{id}/files", s.auth(http.HandlerFunc(s.filesList)))
	mux.Handle("GET /api/v1/sites/{id}/files/content", s.auth(http.HandlerFunc(s.filesDownload)))
	mux.Handle("PUT /api/v1/sites/{id}/files/content", s.auth(http.HandlerFunc(s.filesWrite)))
	mux.Handle("POST /api/v1/sites/{id}/files/mkdir", s.auth(http.HandlerFunc(s.filesMkdir)))
	mux.Handle("POST /api/v1/sites/{id}/files/rename", s.auth(http.HandlerFunc(s.filesRename)))
	mux.Handle("DELETE /api/v1/sites/{id}/files", s.auth(http.HandlerFunc(s.filesDelete)))
	mux.Handle("POST /api/v1/sites/{id}/files/chmod", s.auth(http.HandlerFunc(s.filesChmod)))
	mux.Handle("POST /api/v1/sites/{id}/files/zip", s.auth(http.HandlerFunc(s.filesZip)))
	mux.Handle("POST /api/v1/sites/{id}/files/unzip", s.auth(http.HandlerFunc(s.filesUnzip)))
	mux.Handle("GET /api/v1/sites/{id}/files/trash", s.auth(http.HandlerFunc(s.filesTrashList)))
	mux.Handle("POST /api/v1/sites/{id}/files/trash/restore", s.auth(http.HandlerFunc(s.filesTrashRestore)))
	mux.Handle("DELETE /api/v1/sites/{id}/files/trash", s.auth(http.HandlerFunc(s.filesTrashDelete)))
	mux.Handle("GET /api/v1/sites/{id}/db/tables", s.auth(http.HandlerFunc(s.dbTablesGet)))
	mux.Handle("POST /api/v1/sites/{id}/db/maintain", s.auth(http.HandlerFunc(s.dbMaintain)))
	mux.Handle("GET /api/v1/sites/{id}/db/privileges", s.auth(http.HandlerFunc(s.dbPrivileges)))
	mux.Handle("GET /api/v1/sites/{id}/db/dump/download", s.auth(s.sessionOnly(http.HandlerFunc(s.dbDump))))
	mux.Handle("GET /api/v1/sites/{id}/db/uploads", s.auth(http.HandlerFunc(s.dbUploadList)))
	mux.Handle("PUT /api/v1/sites/{id}/db/uploads/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.dbUploadPut))))
	mux.Handle("DELETE /api/v1/sites/{id}/db/uploads/{name}", s.auth(s.sessionOnly(http.HandlerFunc(s.dbUploadDelete))))
	mux.Handle("POST /api/v1/sites/{id}/db/import", s.auth(s.sessionOnly(http.HandlerFunc(s.dbImport))))
	mux.Handle("GET /api/v1/sites/{id}/db/remote", s.auth(http.HandlerFunc(s.dbRemoteGet)))
	mux.Handle("POST /api/v1/sites/{id}/db/remote", s.auth(s.sessionOnly(http.HandlerFunc(s.dbRemoteAdd))))
	mux.Handle("DELETE /api/v1/sites/{id}/db/remote", s.auth(s.sessionOnly(http.HandlerFunc(s.dbRemoteDel))))
	mux.Handle("GET /api/v1/system/php", s.auth(s.adminOrToken(s.phpSysGet)))
	mux.Handle("GET /api/v1/system/php/status", s.auth(s.adminOrToken(s.phpSysStatus)))
	mux.Handle("POST /api/v1/system/php/install", s.auth(s.adminOrToken(s.phpSysAction("install"))))
	mux.Handle("POST /api/v1/system/php/remove", s.auth(s.adminOrToken(s.phpSysAction("remove"))))
	mux.Handle("POST /api/v1/system/php/repo", s.auth(s.sessionOnly(s.adminOnly(s.phpSysRepo))))
	mux.Handle("GET /api/v1/system/db-remote", s.auth(s.sessionOnly(s.adminOnly(s.dbRemoteServerGet))))
	mux.Handle("PUT /api/v1/system/db-remote", s.auth(s.sessionOnly(s.adminOnly(s.dbRemoteServerPut))))
	mux.Handle("GET /api/v1/sites/{id}/db", s.auth(http.HandlerFunc(s.dbInfo)))
	mux.Handle("POST /api/v1/sites/{id}/db/clean", s.auth(http.HandlerFunc(s.dbClean)))
	mux.Handle("POST /api/v1/sites/{id}/clone", s.auth(http.HandlerFunc(s.cloneSite)))
	mux.Handle("POST /api/v1/sites/{id}/push", s.auth(http.HandlerFunc(s.pushSite)))
	mux.Handle("GET /api/v1/audit", s.auth(http.HandlerFunc(s.listAudit)))
	// Bayiler (docs/bayiler.md): yönetici uçları "resellers", bayinin kendi uçları "reseller". Hesap açma/silme (parola içerir) yalnızca oturumla.
	mux.Handle("GET /api/v1/resellers", s.auth(s.adminOrFullToken(s.resellersList)))
	mux.Handle("POST /api/v1/resellers", s.auth(s.sessionOnly(s.adminOnly(s.resellerCreate))))
	mux.Handle("GET /api/v1/resellers/{rid}", s.auth(s.adminOrFullToken(s.resellerGet)))
	mux.Handle("PATCH /api/v1/resellers/{rid}", s.auth(s.adminOrFullToken(s.resellerPatch)))
	mux.Handle("DELETE /api/v1/resellers/{rid}", s.auth(s.sessionOnly(s.adminOnly(s.resellerDelete))))
	mux.Handle("GET /api/v1/reseller", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerSelf))))
	mux.Handle("PATCH /api/v1/reseller", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerBrandSet))))
	mux.Handle("GET /api/v1/reseller/customers", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerCustomers))))
	mux.Handle("POST /api/v1/reseller/customers", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerCustomerCreate))))
	mux.Handle("PATCH /api/v1/reseller/customers/{uid}", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerCustomerPatch))))
	mux.Handle("PUT /api/v1/reseller/customers/{uid}/sites", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerCustomerSites))))
	mux.Handle("DELETE /api/v1/reseller/customers/{uid}", s.auth(s.sessionOnly(http.HandlerFunc(s.resellerCustomerDelete))))
	mux.HandleFunc("GET /api/v1/openapi.json", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, openAPI(mux.patterns)) })
	s.self = secureHeaders(mux)
	return s.self
}

// ---- helpers ----

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		// Mutating requests must be JSON: blocks classic cross-site form posts.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodDelete &&
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeErr(w, 415, "Content-Type application/json gerekli")
			return
		}
		bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.Method == http.MethodDelete && !bearer && r.Header.Get("X-Requested-With") == "" {
			writeErr(w, 403, "X-Requested-With başlığı gerekli")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	// A nil []string "steps" is encoded as null and crashed the UI (steps.length / steps.join on a site page). A raw
	// `"steps":null` cannot occur inside a JSON string (quotes there are escaped), so the replacement is exact.
	b = bytes.ReplaceAll(b, []byte(`"steps":null`), []byte(`"steps":[]`))
	_, _ = w.Write(append(b, '\n'))
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// auth accepts a browser session cookie or an API token ("Authorization: Bearer bk_...").
// Read-only tokens may only read (and run scans); tokens can never manage tokens.
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			ip := s.clientIP(r)
			if s.rateLimited(ip) {
				writeErr(w, 429, "çok fazla deneme")
				return
			}
			t, err := s.st.TokenByHash(hashToken(strings.TrimPrefix(h, "Bearer ")))
			if err != nil {
				s.recordFail(ip)
				writeErr(w, 401, "token geçersiz")
				return
			}
			// Süre ve IP denetimi kapsam denetiminden önce: reddedilen istek hiçbir ayrıntıyı (403/404 farkı) sızdırmaz.
			if code, msg := s.tokenGate(r, t, ip); code != 0 {
				writeErr(w, code, msg)
				return
			}
			if t.Scope == "read" && !readOnlyOK(r) {
				writeErr(w, 403, "bu token salt okunur")
				return
			}
			if t.Scope == "custom" && !permAllows(t.Perms, r) {
				writeErr(w, 403, "bu token bu kaynak veya işlem için yetkili değil")
				return
			}
			if t.SiteScoped && !siteScopeAllows(t.Sites, r) {
				writeErr(w, 403, "bu token bu siteye veya uca erişemez")
				return
			}
			s.st.TouchToken(t.ID)
			u := &store.User{Username: "token:" + t.Name, Role: t.Scope}
			ctx := context.WithValue(r.Context(), ctxKey{}, u)
			ctx = context.WithValue(ctx, tokenKey{}, t)
			if t.SiteScoped {
				set := map[int64]bool{}
				for _, id := range t.Sites {
					set[id] = true
				}
				u.Sites = t.Sites
				if u.Sites == nil {
					u.Sites = []int64{}
				}
				ctx = context.WithValue(ctx, tokenSitesKey{}, set)
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, scopeKey{}, "token")))
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil {
			writeErr(w, 401, "oturum gerekli")
			return
		}
		u, err := s.st.UserBySession(hashToken(c.Value))
		if err != nil {
			writeErr(w, 401, "oturum geçersiz")
			return
		}
		if !s.roleAllows(u, r) {
			if u.Role == "reseller" {
				s.denyAudit(r, u) // yetki yükseltme denemeleri denetim kaydında görünür
			}
			writeErr(w, 403, "bu işlem için yetkiniz yok")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	})
}

func readOnlyOK(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/scan") || strings.HasSuffix(r.URL.Path, "/malware-scan"))
}

// sessionOnly rejects API tokens: used for token management, passwords and secrets.
func (s *Server) sessionOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(scopeKey{}) != nil {
			writeErr(w, 403, "bu işlem için tarayıcı oturumu gerekli (token yetmez)")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func userOf(r *http.Request) *store.User { return r.Context().Value(ctxKey{}).(*store.User) }

// audit: isteği yapan kullanıcı/token adına, istemci IP'siyle denetim kaydı yazar.
func (s *Server) audit(r *http.Request, action, detail string) {
	s.st.AuditIP(userOf(r).Username, action, detail, s.clientIP(r))
}

// auditAs: eylemi yapan kimlik istek bağlamından farklıysa (giriş, kurulum, geçiş sonu) açıkça belirtilir.
func (s *Server) auditAs(r *http.Request, actor, action, detail string) {
	s.st.AuditIP(actor, action, detail, s.clientIP(r))
}

// uaOf: oturum ve giriş kaydı için tarayıcı bilgisi (denetim amaçlı; kırpılır, denetim karakterleri atılır).
func uaOf(r *http.Request) string { return clip(r.UserAgent(), 200) }

// clip: kontrol karakterlerini boşluğa çevirip en çok n karakter bırakır (günlüğe yazılan kullanıcı girdisi için).
func clip(v string, n int) string {
	v = strings.Map(func(c rune) rune {
		if c < 32 || c == 127 {
			return ' '
		}
		return c
	}, v)
	if r := []rune(v); len(r) > n {
		v = string(r[:n])
	}
	return strings.TrimSpace(v)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) error {
	tok := newToken()
	if err := s.st.CreateSessionMeta(hashToken(tok), u.ID, sessionTTL, s.clientIP(r), uaOf(r)); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true,
		Secure: s.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	return nil
}

// ---- auth handlers ----

type creds struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Code     string `json:"code,omitempty"` // 2FA code or recovery code
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, _ := s.st.UserCount()
	writeJSON(w, 200, map[string]bool{"needs_setup": n == 0, "token_required": n == 0 && s.SetupTokenFile != ""})
}

type setupReq struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	SetupToken string `json:"setup_token,omitempty"` // kurulumda üretilen tek kullanımlık belirteç
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var c setupReq
	if err := decode(r, &c); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if n, _ := s.st.UserCount(); n > 0 {
		writeErr(w, 409, "kurulum zaten yapılmış")
		return
	}
	// Belirteç, kimliksiz bu uçta ilk yöneticiyi kimin oluşturabileceğini belirleyen tek şeydir:
	// kurulum betiğinin çıktısını ya da sunucudaki dosyayı göremeyen biri hesabı alamaz.
	if code, msg := s.checkSetupToken(r, c.SetupToken); code != 0 {
		writeErr(w, code, msg)
		return
	}
	c.Username = strings.TrimSpace(c.Username)
	if len(c.Username) < 3 {
		writeErr(w, 400, "kullanıcı adı en az 3 karakter olmalı")
		return
	}
	if msg := passwordProblem(c.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	s.mu.Lock() // serialize so only one first admin can ever be created
	defer s.mu.Unlock()
	if n, _ := s.st.UserCount(); n > 0 {
		writeErr(w, 409, "kurulum zaten yapılmış")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	u, err := s.st.CreateUser(c.Username, string(hash), "admin")
	if err != nil {
		writeErr(w, 500, "kullanıcı oluşturulamadı")
		return
	}
	if s.SetupTokenFile != "" {
		if err := os.Remove(s.SetupTokenFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("kurulum belirteci silinemedi (%s): %v", s.SetupTokenFile, err) // kullanıcı var: setup zaten 409 döner
		}
	}
	s.auditAs(r, u.Username, "setup", "ilk yönetici oluşturuldu")
	s.st.RecordLogin(u.ID, u.Username, s.clientIP(r), uaOf(r), "", true)
	if err := s.startSession(w, r, u); err != nil {
		writeErr(w, 500, "oturum açılamadı")
		return
	}
	writeJSON(w, 201, u)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	var c creds
	if err := decode(r, &c); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	// Hak, denetimle aynı kilitte ayrılır (bcrypt'ten önce): eşzamanlı istekler sınırı aşamaz.
	// Sınır hem adres hem kullanıcı adı başınadır; çok adresten tek hesaba deneme de durur.
	att, ok := s.reserve(ip, rateUserKey(c.Username))
	if !ok {
		writeErr(w, 429, "çok fazla deneme, 10 dakika sonra tekrar deneyin")
		return
	}
	defer att.ok() // fail() çağrılmamışsa (başarı, ya da tahmin içermeyen yanıt) hak iade edilir
	typed := clip(strings.TrimSpace(c.Username), 64)
	ua := uaOf(r)
	u, err := s.st.UserByName(strings.TrimSpace(c.Username))
	hash := string(dummyHash) // equalize timing when the user does not exist
	if err == nil {
		hash = u.PasswordHash
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)) != nil || err != nil {
		att.fail()
		if err != nil {
			s.st.RecordLogin(0, typed, ip, ua, "unknown_user", false)
		} else {
			s.st.RecordLogin(u.ID, u.Username, ip, ua, "bad_password", false)
		}
		writeErr(w, 401, "kullanıcı adı veya parola hatalı")
		return
	}
	// Askıdaki hesap: parola doğruysa nedeni söylenir (parolayı bilmeyen hesabın varlığını öğrenemez).
	if u.Disabled {
		s.st.RecordLogin(u.ID, u.Username, ip, ua, "disabled", false)
		s.auditAs(r, u.Username, "login.failed", "hesap askıda: "+ip)
		writeJSON(w, 403, map[string]any{"error": "hesabınız askıya alınmış; yöneticinizle görüşün", "disabled": true})
		return
	}
	if u.TOTPEnabled {
		if strings.TrimSpace(c.Code) == "" {
			writeJSON(w, 401, map[string]any{"error": "doğrulama kodu gerekli", "need_code": true})
			return
		}
		if !s.checkSecondFactor(u, c.Code) {
			att.fail()
			s.st.RecordLogin(u.ID, u.Username, ip, ua, "bad_code", false)
			writeErr(w, 401, "doğrulama kodu hatalı")
			return
		}
	}
	if err := s.startSession(w, r, u); err != nil {
		writeErr(w, 500, "oturum açılamadı")
		return
	}
	s.st.RecordLogin(u.ID, u.Username, ip, ua, "", true)
	s.auditAs(r, u.Username, "login", ip)
	writeJSON(w, 200, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		_ = s.st.DeleteSession(hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if u.Role == "client" {
		u.Sites, _ = s.st.UserSites(u.ID)
		if _, err := r.Cookie(adminBackCookie); err == nil {
			u.Impersonated = true
		}
	}
	// Beyaz etiket: bayi ve bayinin müşterisi kendi bayisinin panel adı/logosunu görür (yoksa varsayılan).
	if u.Role == "reseller" || u.Role == "client" {
		if b := s.st.BrandFor(u.ID); b != nil {
			writeJSON(w, 200, struct {
				*store.User
				Brand *store.Brand `json:"brand"`
			}{u, b})
			return
		}
	}
	writeJSON(w, 200, u)
}

// ---- sites ----

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListSites()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	if own, scoped := s.scopedSiteIDs(userOf(r)); scoped { // müşteri ve bayi yalnızca kendi sitelerini görür
		l = filterSites(l, idSet(own))
	} else if set, ok := r.Context().Value(tokenSitesKey{}).(map[int64]bool); ok {
		l = filterSites(l, set) // site kısıtlı token yalnızca izinli siteleri görür
	}
	writeJSON(w, 200, l)
}

type createSiteReq struct {
	RepoURL    string            `json:"repo_url"`
	Branch     string            `json:"branch"`
	Env        map[string]string `json:"env"`
	Domain     string            `json:"domain"`
	Kind       string            `json:"kind"`
	AdminEmail string            `json:"admin_email"`
	DryRun     bool              `json:"dry_run"` // agents can preview without side effects
	// WordPress install choices
	PHPVersion    string `json:"php_version"`
	WPVersion     string `json:"wp_version"`
	Locale        string `json:"locale"`
	Title         string `json:"title"`
	AdminUser     string `json:"admin_user"`
	AdminPassword string `json:"admin_password"`
}

func (s *Server) createSite(w http.ResponseWriter, r *http.Request) {
	var req createSiteReq
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	domain, err := sites.ValidateDomain(req.Domain)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !sites.Kinds[req.Kind] {
		writeErr(w, 400, "tür wordpress, nextjs, node veya static olmalı")
		return
	}
	reseller := userOf(r).Role == "reseller" // bayi: tür kısıtı, kota denetimi ve sahiplik kaydı (resellers.go)
	if reseller && !resellerSiteKinds[req.Kind] {
		writeErr(w, 403, "bayi yalnızca wordpress ve static site açabilir; Node/Next.js kurulumunu yöneticiniz yapar")
		return
	}
	if req.Kind == "wordpress" {
		if err := sites.ValidateEmail(req.AdminEmail); err != nil {
			writeErr(w, 400, "WordPress için geçerli bir yönetici e-postası gerekli")
			return
		}
	}
	preq := sites.Request{Domain: domain, Kind: req.Kind, AdminEmail: strings.TrimSpace(req.AdminEmail)}
	if req.Kind == "wordpress" {
		preq.PHPVersion, preq.WPVersion, preq.Locale, preq.Title = req.PHPVersion, req.WPVersion, req.Locale, strings.TrimSpace(req.Title)
		preq.AdminUser, preq.AdminPassword = strings.TrimSpace(req.AdminUser), req.AdminPassword
		if err := sites.ValidateWPOptions(preq); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	isApp := req.Kind == "nextjs" || req.Kind == "node"
	if isApp {
		if req.Branch == "" {
			req.Branch = "main"
		}
		for _, e := range []error{sites.ValidateRepoURL(req.RepoURL), sites.ValidateBranch(req.Branch), sites.ValidateEnv(req.Env)} {
			if e != nil {
				writeErr(w, 400, e.Error())
				return
			}
		}
		preq.RepoURL, preq.Branch, preq.Env = strings.TrimSpace(req.RepoURL), req.Branch, req.Env
	}
	if req.DryRun {
		res, _ := sites.DryRun{}.Provision(preq)
		writeJSON(w, 200, map[string]any{"dry_run": true, "steps": res.Steps})
		return
	}
	if existing, _ := s.st.ListSites(); existing != nil {
		for _, e := range existing {
			if e.Domain == domain {
				writeErr(w, 409, "bu alan adı zaten ekli")
				return
			}
		}
	}
	s.createMu.Lock() // serialize creates so port allocation and provisioning cannot race
	defer s.createMu.Unlock()
	if reseller { // kota, oluşturmalar sıralıyken denetlenir: iki eşzamanlı istek son kotayı birlikte aşamaz
		if why := s.resellerSiteGate(userOf(r).ID); why != "" {
			s.audit(r, "site.create.failed", domain+": "+why)
			writeErr(w, 403, why)
			return
		}
		// Kurulum dakikalar sürebilir: bu sırada bayi silinemesin (resellerDelete/deleteUser süren kurulumda 409 verir).
		if !s.resellerCreateBegin(userOf(r).ID) {
			writeErr(w, 403, "bayi kaydı bulunamadı")
			return
		}
		defer s.resellerCreateEnd(userOf(r).ID)
	}
	if isApp {
		port, err := s.st.NextPort(sites.PortMin, sites.PortMax)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		preq.Port = port
	}
	res, err := s.prov.Provision(preq)
	if err != nil {
		writeErr(w, 500, "kurulum başarısız: "+err.Error())
		return
	}
	steps := res.Steps
	var site *store.Site
	if reseller { // site kaydı ve bayi sahipliği tek işlemde: biri yazılamazsa ikisi de yazılmaz
		site, err = s.st.CreateResellerSite(userOf(r).ID, domain, req.Kind, "active", preq.Port, preq.RepoURL, preq.Branch)
	} else {
		site, err = s.st.CreateSite(domain, req.Kind, "active", preq.Port, preq.RepoURL, preq.Branch)
	}
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, 409, "bu alan adı zaten ekli")
			return
		}
		if reseller { // kurulan site sahipsiz (yöneticiye ait sayılan) kalmasın: sunucudan geri alınır
			msg := "bayiye bağlanamadı: " + err.Error()
			if derr := s.prov.Deprovision(domain); derr != nil {
				msg += "; geri alma başarısız: " + derr.Error()
			} else {
				msg += "; kurulum geri alındı"
			}
			s.audit(r, "site.create.failed", clip(domain+": "+msg, 300))
			writeErr(w, 500, "site bayi kaydına bağlanamadı, kurulum geri alındı; yeniden deneyin ya da yöneticinize bildirin")
			return
		}
		// UNIQUE dışında bir hatada (kilit, disk dolu...) sunucuda kurulmuş ama panelde kaydı olmayan site kalırdı
		// (silinemez, aynı alan adı yeniden eklenemez): kurulum geri alınır.
		msg := "site kaydedilemedi: " + err.Error()
		if derr := s.prov.Deprovision(domain); derr != nil {
			msg += "; geri alma başarısız: " + derr.Error()
			s.audit(r, "site.create.failed", clip(domain+": "+msg, 300))
			writeErr(w, 500, "site kaydedilemedi ve kurulum geri alınamadı (sunucuda sahipsiz site kalmış olabilir; elle silmeniz gerekebilir)")
			return
		}
		s.audit(r, "site.create.failed", clip(domain+": "+msg+"; kurulum geri alındı", 300))
		writeErr(w, 500, "site kaydedilemedi, kurulum geri alındı; yeniden deneyin")
		return
	}
	s.audit(r, "site.create", domain+" ("+req.Kind+")")
	writeJSON(w, 201, map[string]any{"site": site, "steps": steps, "credentials": res.Credentials})
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return
	}
	site, err := s.st.SiteByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "site bulunamadı")
		return
	} else if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	if !needConfirm(w, site, r.URL.Query().Get("confirm_domain"), "site, dosyaları ve veritabanıyla KALICI olarak silinecek") {
		return
	}
	if err := s.prov.Deprovision(site.Domain); err != nil {
		writeErr(w, 500, "silinemedi: "+err.Error())
		return
	}
	_ = s.st.DeleteSite(id)
	// Trafik satırları toplayıcı kilidi altında silinir: yarım kalan bir toplama (alan adı listesi silmeden önce alınmış)
	// bittikten sonra silinir, böylece silinen alan adının satırları yeniden yazılıp aynı adla açılacak yeni siteye kalmaz.
	s.watch.trafficMu.Lock()
	s.st.DeleteTraffic(strings.ToLower(site.Domain))
	s.watch.trafficMu.Unlock()
	s.st.DeleteCatalogInstall(site.Domain)
	s.audit(r, "site.delete", site.Domain)
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

// mentionsDomain: alan adı yalnızca tam sözcük olarak geçiyorsa true (önünde/ardında alan adı karakteri yok).
func mentionsDomain(text, dom string) bool {
	text = strings.ToLower(text)
	isDom := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' }
	for i := 0; ; {
		j := strings.Index(text[i:], dom)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(dom)
		okL := a == 0 || !(isDom(text[a-1]) || text[a-1] == '.')
		okR := b == len(text) || !(isDom(text[b]) || (text[b] == '.' && b+1 < len(text) && isDom(text[b+1])))
		if okL && okR {
			return true
		}
		i = a + 1
	}
}

type deployReq struct {
	Env map[string]string `json:"env"` // optional: replaces the app's environment
}

func (s *Server) appSite(w http.ResponseWriter, r *http.Request) *store.Site {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return nil
	}
	site, err := s.st.SiteByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "site bulunamadı")
		return nil
	} else if err != nil {
		writeErr(w, 500, "hata")
		return nil
	}
	if site.Kind != "nextjs" && site.Kind != "node" {
		writeErr(w, 400, "bu işlem yalnızca Next.js/Node siteleri için")
		return nil
	}
	return site
}

func (s *Server) deploySite(w http.ResponseWriter, r *http.Request) {
	site := s.appSite(w, r)
	if site == nil {
		return
	}
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return
	}
	var body deployReq
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
	}
	if err := sites.ValidateEnv(body.Env); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.Deploy(sites.Request{Domain: site.Domain, Kind: site.Kind, Port: site.Port,
		RepoURL: site.RepoURL, Branch: site.Branch, Env: body.Env})
	if err != nil {
		s.audit(r, "site.deploy.failed", site.Domain)
		writeErr(w, 500, "yayın başarısız: "+err.Error())
		return
	}
	s.audit(r, "site.deploy", site.Domain)
	writeJSON(w, 200, map[string]any{"steps": res.Steps})
}

func (s *Server) siteLogs(w http.ResponseWriter, r *http.Request) {
	site := s.appSite(w, r)
	if site == nil {
		return
	}
	txt, err := s.prov.Logs(site.Domain)
	if err != nil {
		writeErr(w, 500, "günlük alınamadı")
		return
	}
	writeJSON(w, 200, map[string]string{"logs": txt})
}
