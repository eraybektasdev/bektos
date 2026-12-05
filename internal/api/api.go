// Package api exposes the panel's REST API (the single source of truth for UI and agents).
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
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
	mon      monitorState
	fails    map[string][]time.Time // login rate limiting by IP
	// Secure cookie flag; true when served over HTTPS.
	SecureCookies bool
	// TrustProxy: take the client IP from X-Forwarded-For when the peer is loopback (Caddy in front).
	TrustProxy bool
	// PanelPort: TCP port the panel itself listens on when it is reachable from outside (0 = loopback only).
	notifyAllowLocal bool   // tests only
	cfBase           string // tests only: Cloudflare API base URL
	ImportDir        string // where uploaded site archives wait for the agent (default /var/lib/bektos/incoming)
	PanelPort        int
	self             http.Handler // the full handler, for in-process calls (assistant)
	// Vulnerability feed (WordPress security scans)
	Vuln     *vuln.Holder
	FeedPath string
	FeedURL  string // Wordfence (optional source)
	// BuildFeed builds the bektoswp feed into FeedPath; replaceable in tests.
	BuildFeed func(ctx context.Context, progress func(string)) error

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

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy-password"), bcrypt.DefaultCost)

func (s *Server) Handler() http.Handler {
	mux := &recMux{ServeMux: http.NewServeMux()}
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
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
	mux.Handle("GET /api/v1/tokens", s.auth(s.sessionOnly(http.HandlerFunc(s.listTokens))))
	mux.Handle("POST /api/v1/tokens", s.auth(s.sessionOnly(http.HandlerFunc(s.createToken))))
	mux.Handle("DELETE /api/v1/tokens/{id}", s.auth(s.sessionOnly(http.HandlerFunc(s.deleteToken))))
	mux.Handle("GET /api/v1/sites/{id}/backups", s.auth(http.HandlerFunc(s.listBackups)))
	mux.Handle("POST /api/v1/sites/{id}/backups", s.auth(http.HandlerFunc(s.createBackup)))
	mux.Handle("POST /api/v1/sites/{id}/backups/{name}/restore", s.auth(http.HandlerFunc(s.restoreBackup)))
	mux.Handle("DELETE /api/v1/sites/{id}/backups/{name}", s.auth(http.HandlerFunc(s.deleteBackup)))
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
	mux.Handle("GET /api/v1/dns", s.auth(http.HandlerFunc(s.dnsStatus)))
	mux.Handle("PUT /api/v1/dns", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsSet))))
	mux.Handle("DELETE /api/v1/dns", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsClear))))
	mux.Handle("GET /api/v1/dns/zones", s.auth(http.HandlerFunc(s.dnsZones)))
	mux.Handle("GET /api/v1/dns/zones/{zone}/records", s.auth(http.HandlerFunc(s.dnsRecords)))
	mux.Handle("POST /api/v1/dns/zones/{zone}/records", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsAdd))))
	mux.Handle("DELETE /api/v1/dns/zones/{zone}/records/{id}", s.auth(s.sessionOnly(http.HandlerFunc(s.dnsDelete))))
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
	mux.Handle("GET /api/v1/security", s.auth(http.HandlerFunc(s.secStatus)))
	mux.Handle("POST /api/v1/security/waf", s.auth(s.sessionOnly(http.HandlerFunc(s.secWAF))))
	mux.Handle("POST /api/v1/sites/{id}/malware-scan", s.auth(http.HandlerFunc(s.malwareScan)))
	mux.Handle("POST /api/v1/sites/{id}/quarantine", s.auth(s.sessionOnly(http.HandlerFunc(s.quarantineFile))))
	mux.Handle("POST /api/v1/sites/{id}/core-repair", s.auth(s.sessionOnly(http.HandlerFunc(s.coreRepair))))
	mux.Handle("GET /api/v1/wizard/options", s.auth(http.HandlerFunc(s.wizardOptions)))
	mux.Handle("GET /api/v1/sites/{id}/wp", s.auth(http.HandlerFunc(s.wpOverview)))
	mux.Handle("GET /api/v1/sites/{id}/wp/settings", s.auth(http.HandlerFunc(s.wpSettings)))
	mux.Handle("POST /api/v1/sites/{id}/wp/setting", s.auth(s.sessionOnly(http.HandlerFunc(s.wpSetting))))
	mux.Handle("POST /api/v1/sites/{id}/wp/plugin", s.auth(s.sessionOnly(s.wpItem("plugin"))))
	mux.Handle("POST /api/v1/sites/{id}/wp/theme", s.auth(s.sessionOnly(s.wpItem("theme"))))
	mux.Handle("POST /api/v1/sites/{id}/wp/login", s.auth(s.sessionOnly(http.HandlerFunc(s.wpLogin))))
	mux.Handle("GET /api/v1/sites/{id}/domains", s.auth(s.domainsExt("domains.list")))
	mux.Handle("POST /api/v1/sites/{id}/domains", s.auth(s.sessionOnly(s.adminOnly(s.domainsExt("domains.add")))))
	mux.Handle("DELETE /api/v1/sites/{id}/domains", s.auth(s.sessionOnly(s.adminOnly(s.domainsExt("domains.del")))))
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
	mux.Handle("GET /api/v1/sites/{id}/hook", s.auth(http.HandlerFunc(s.hookStatus)))
	mux.Handle("POST /api/v1/sites/{id}/hook", s.auth(s.sessionOnly(http.HandlerFunc(s.hookEnable))))
	mux.Handle("DELETE /api/v1/sites/{id}/hook", s.auth(s.sessionOnly(http.HandlerFunc(s.hookDisable))))
	mux.HandleFunc("POST /api/v1/hooks/deploy/{id}", s.hookDeploy)
	mux.Handle("GET /api/v1/sites/{id}/limits", s.auth(http.HandlerFunc(s.limitsGet)))
	mux.Handle("PUT /api/v1/sites/{id}/limits", s.auth(s.sessionOnly(http.HandlerFunc(s.limitsSet))))
	mux.Handle("GET /api/v1/traffic", s.auth(http.HandlerFunc(s.trafficGet)))
	mux.Handle("GET /api/v1/services", s.auth(http.HandlerFunc(s.servicesGet)))
	mux.Handle("GET /api/v1/ssl", s.auth(http.HandlerFunc(s.sslList)))
	mux.Handle("GET /api/v1/updates", s.auth(http.HandlerFunc(s.updList)))
	mux.Handle("POST /api/v1/updates/check", s.auth(s.sessionOnly(http.HandlerFunc(s.updCheck))))
	mux.Handle("POST /api/v1/updates/apply", s.auth(s.sessionOnly(http.HandlerFunc(s.updApply))))
	mux.Handle("GET /api/v1/apps", s.auth(http.HandlerFunc(s.appsList)))
	mux.Handle("POST /api/v1/apps", s.auth(s.sessionOnly(http.HandlerFunc(s.appsInstall))))
	mux.Handle("POST /api/v1/apps/{appid}/start", s.auth(s.sessionOnly(s.appsAction("start"))))
	mux.Handle("POST /api/v1/apps/{appid}/stop", s.auth(s.sessionOnly(s.appsAction("stop"))))
	mux.Handle("DELETE /api/v1/apps/{appid}", s.auth(s.sessionOnly(s.appsAction("remove"))))
	mux.Handle("GET /api/v1/sites/{id}/cache", s.auth(http.HandlerFunc(s.cacheStatus)))
	mux.Handle("POST /api/v1/sites/{id}/cache", s.auth(s.sessionOnly(http.HandlerFunc(s.cacheEnable))))
	mux.Handle("DELETE /api/v1/sites/{id}/cache", s.auth(s.sessionOnly(http.HandlerFunc(s.cacheDisable))))
	mux.Handle("POST /api/v1/sites/{id}/cache/flush", s.auth(s.sessionOnly(http.HandlerFunc(s.cacheFlush))))
	mux.Handle("GET /api/v1/sites/{id}/sftp", s.auth(http.HandlerFunc(s.sftpStatus)))
	mux.Handle("POST /api/v1/sites/{id}/sftp", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpEnable))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpDisable))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/password", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpReset))))
	mux.Handle("POST /api/v1/sites/{id}/sftp/key", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpSetKey))))
	mux.Handle("DELETE /api/v1/sites/{id}/sftp/key", s.auth(s.sessionOnly(http.HandlerFunc(s.sftpClearKey))))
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
	mux.Handle("GET /api/v1/sites/{id}/db", s.auth(http.HandlerFunc(s.dbInfo)))
	mux.Handle("POST /api/v1/sites/{id}/db/clean", s.auth(http.HandlerFunc(s.dbClean)))
	mux.Handle("POST /api/v1/sites/{id}/clone", s.auth(http.HandlerFunc(s.cloneSite)))
	mux.Handle("POST /api/v1/sites/{id}/push", s.auth(http.HandlerFunc(s.pushSite)))
	mux.Handle("GET /api/v1/audit", s.auth(http.HandlerFunc(s.listAudit)))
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
	_ = json.NewEncoder(w).Encode(v)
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

func (s *Server) clientIP(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	// Behind Caddy on this host the peer is loopback and Caddy sets X-Forwarded-For to the real
	// client. Only believe it when explicitly enabled AND the peer is loopback.
	if s.TrustProxy && (h == "127.0.0.1" || h == "::1") {
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			parts := strings.Split(xf, ",")
			return strings.TrimSpace(parts[len(parts)-1]) // rightmost: appended by our own proxy
		}
	}
	return h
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
			if t.Scope == "read" && !readOnlyOK(r) {
				writeErr(w, 403, "bu token salt okunur")
				return
			}
			if t.Scope == "custom" && !permAllows(t.Perms, r) {
				writeErr(w, 403, "bu token bu kaynak veya işlem için yetkili değil")
				return
			}
			u := &store.User{Username: "token:" + t.Name, Role: t.Scope}
			ctx := context.WithValue(r.Context(), ctxKey{}, u)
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

func (s *Server) startSession(w http.ResponseWriter, u *store.User) error {
	tok := newToken()
	if err := s.st.CreateSession(hashToken(tok), u.ID, sessionTTL); err != nil {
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
	writeJSON(w, 200, map[string]bool{"needs_setup": n == 0})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var c creds
	if err := decode(r, &c); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	c.Username = strings.TrimSpace(c.Username)
	if len(c.Username) < 3 || len(c.Password) < 10 {
		writeErr(w, 400, "kullanıcı adı en az 3, parola en az 10 karakter olmalı")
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
	s.st.Audit(u.Username, "setup", "ilk yönetici oluşturuldu")
	if err := s.startSession(w, u); err != nil {
		writeErr(w, 500, "oturum açılamadı")
		return
	}
	writeJSON(w, 201, u)
}

func (s *Server) rateLimited(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := time.Now().Add(-10 * time.Minute)
	kept := s.fails[ip][:0]
	for _, t := range s.fails[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	s.fails[ip] = kept
	return len(kept) >= 10
}

func (s *Server) recordFail(ip string) {
	s.mu.Lock()
	s.fails[ip] = append(s.fails[ip], time.Now())
	s.mu.Unlock()
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if s.rateLimited(ip) {
		writeErr(w, 429, "çok fazla deneme, 10 dakika sonra tekrar deneyin")
		return
	}
	var c creds
	if err := decode(r, &c); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	u, err := s.st.UserByName(strings.TrimSpace(c.Username))
	hash := string(dummyHash) // equalize timing when the user does not exist
	if err == nil {
		hash = u.PasswordHash
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)) != nil || err != nil {
		s.recordFail(ip)
		writeErr(w, 401, "kullanıcı adı veya parola hatalı")
		return
	}
	if u.TOTPEnabled {
		if strings.TrimSpace(c.Code) == "" {
			writeJSON(w, 401, map[string]any{"error": "doğrulama kodu gerekli", "need_code": true})
			return
		}
		if !s.checkSecondFactor(u, c.Code) {
			s.recordFail(ip)
			writeErr(w, 401, "doğrulama kodu hatalı")
			return
		}
	}
	if err := s.startSession(w, u); err != nil {
		writeErr(w, 500, "oturum açılamadı")
		return
	}
	s.st.Audit(u.Username, "login", ip)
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
	writeJSON(w, 200, u)
}

// ---- sites ----

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListSites()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	if u := userOf(r); u.Role == "client" { // clients only ever see their own sites
		own, _ := s.st.UserSites(u.ID)
		set := map[int64]bool{}
		for _, id := range own {
			set[id] = true
		}
		kept := l[:0:0]
		for _, x := range l {
			if set[x.ID] {
				kept = append(kept, x)
			}
		}
		l = kept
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
	site, err := s.st.CreateSite(domain, req.Kind, "active", preq.Port, preq.RepoURL, preq.Branch)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, 409, "bu alan adı zaten ekli")
			return
		}
		writeErr(w, 500, "site kaydedilemedi")
		return
	}
	s.st.Audit(userOf(r).Username, "site.create", domain+" ("+req.Kind+")")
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
	if err := s.prov.Deprovision(site.Domain); err != nil {
		writeErr(w, 500, "silinemedi: "+err.Error())
		return
	}
	_ = s.st.DeleteSite(id)
	s.st.Audit(userOf(r).Username, "site.delete", site.Domain)
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListAudit(100)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, l)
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
		s.st.Audit(userOf(r).Username, "site.deploy.failed", site.Domain)
		writeErr(w, 500, "yayın başarısız: "+err.Error())
		return
	}
	s.st.Audit(userOf(r).Username, "site.deploy", site.Domain)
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
