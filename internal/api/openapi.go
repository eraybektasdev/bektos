package api

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// recMux records every pattern registered, so the published OpenAPI document can never drift from the routes.
type recMux struct {
	*http.ServeMux
	patterns []string
}

func (m *recMux) Handle(p string, h http.Handler) {
	m.patterns = append(m.patterns, p)
	m.ServeMux.Handle(p, h)
}

func (m *recMux) HandleFunc(p string, h func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, p)
	m.ServeMux.HandleFunc(p, h)
}

var paramRe = regexp.MustCompile(`\{([a-z]+)\}`)

// openAPI builds a minimal OpenAPI 3.0 document from the registered "METHOD /path" patterns.
func openAPI(patterns []string) map[string]any {
	paths := map[string]map[string]any{}
	ps := append([]string(nil), patterns...)
	sort.Strings(ps)
	for _, p := range ps {
		method, path, ok := strings.Cut(p, " ")
		if !ok {
			continue
		}
		var params []map[string]any
		for _, m := range paramRe.FindAllStringSubmatch(path, -1) {
			params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]string{"type": "string"}})
		}
		tag := "genel"
		if segs := strings.Split(strings.TrimPrefix(path, "/api/v1/"), "/"); len(segs) > 0 && segs[0] != "" {
			tag = segs[0]
			if tag == "sites" && len(segs) > 2 {
				tag = "sites/" + segs[2]
			}
		}
		op := map[string]any{
			"summary": method + " " + path,
			"tags":    []string{tag},
			"responses": map[string]any{
				"200": map[string]string{"description": "Başarılı (JSON)"},
				"400": map[string]string{"description": "Geçersiz istek; gövdede {\"error\": \"…\"}"},
				"401": map[string]string{"description": "Giriş gerekli"},
				"403": map[string]string{"description": "Yetki yok (rol, salt okunur token ya da yalnızca tarayıcı oturumu)"},
			},
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if method != "GET" && method != "DELETE" {
			op["requestBody"] = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]string{"type": "object"}}}}
		}
		if path == "/api/v1/health" || path == "/api/v1/setup" || path == "/api/v1/login" || path == "/api/v1/openapi.json" {
			op["security"] = []any{}
		}
		if paths[path] == nil {
			paths[path] = map[string]any{}
		}
		paths[path][strings.ToLower(method)] = op
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":   "bektOS API",
			"version": "1",
			"description": "bektOS hosting paneli API'si. Giriş: tarayıcı oturumu (çerez) ya da `Authorization: Bearer bk_…` token'ı (Ayarlar → API token'ları). " +
				"Salt okunur token yalnızca GET (ve tarama) yapar. Parola, anahtar ya da komut içeren ve tehlikeli işlemler (güvenlik duvarı, e-posta, DNS, kullanıcılar, cron, SFTP, ek veritabanı, karantina…) " +
				"yalnızca tarayıcı oturumuyla yapılır; token ile çağrılırsa 403 döner. Token'a son kullanma tarihi ve IP kısıtı verilebilir: süre dolunca 401, izinli IP dışında 403 döner. Değiştiren isteklerde `X-Requested-With: x` başlığı gerekir. Yanıtlar JSON, hatalar {\"error\": \"…\"}.",
		},
		"servers": []map[string]string{{"url": "/"}},
		"components": map[string]any{"securitySchemes": map[string]any{
			"bearer": map[string]string{"type": "http", "scheme": "bearer"},
			"cookie": map[string]string{"type": "apiKey", "in": "cookie", "name": cookieName},
		}},
		"security": []map[string][]string{{"bearer": {}}, {"cookie": {}}},
		"paths":    paths,
	}
}

// LLMsText is served at /llms.txt: what an AI agent needs to know to drive the panel.
const LLMsText = `# bektOS

> Ücretsiz, açık kaynak, teknik bilgi gerektirmeyen hosting paneli (cPanel alternatifi): WordPress, Next.js ve Node siteleri, yedek, e-posta, DNS, güvenlik duvarı, izleme.

Bir yapay zekâ ajanı panele iki yoldan bağlanabilir:

- REST API: makine okunur şema /api/v1/openapi.json adresinde. Kimlik: "Authorization: Bearer bk_…" (Ayarlar → API token'ları; "okuma" kapsamı yalnızca okur).
- MCP sunucusu: bektos-mcp ikilisi aynı API'yi MCP araçları olarak sunar (site oluştur, dağıt, yedekle, tarama, kaynak kullanımı, PHP, cron, güvenlik duvarı durumu…).

Kurallar:
- Parola, anahtar ya da komut içeren ve tehlikeli işlemler (güvenlik duvarı, e-posta, DNS, kullanıcılar, cron, SFTP, ek veritabanı, karantina, token yönetimi) yalnızca insanın tarayıcı oturumuyla yapılabilir; token ile 403 döner. Bunları kullanıcıdan isteyin.
- Siteleri oluştururken "dry_run": true ile önizleme yapabilirsiniz.
- Yıkıcı işlemlerden (silme, geri yükleme) önce kullanıcıdan onay alın.
- Tüm eylemler denetim günlüğüne yazılır.

Belgeler: /docs (depodaki docs klasörü): backup, cron, php, monitoring, firewall, mail, dns, malware, sftp, users, notifications.
`

func (s *Server) llms(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(LLMsText))
}

// LLMs is the handler for /llms.txt (mounted by the panel binary next to the UI).
func (s *Server) LLMs() http.HandlerFunc { return s.llms }
