package sites

import "regexp"

// AppDef is one entry of the built-in app catalog. The catalog is fixed in code: the panel never runs
// an image or flags that a user typed in.
type AppDef struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Image       string `json:"image"`
	Port        int    `json:"port"`   // port the app listens on inside the container
	Volume      string `json:"volume"` // path inside the container that keeps the app's data
}

// AppCatalog lists the apps that can be installed. Every one is a single container with one data directory.
func AppCatalog() []AppDef {
	return []AppDef{
		{"uptime-kuma", "Uptime Kuma", "Site ve servis izleme, kesinti bildirimleri", "louislam/uptime-kuma:1", 3001, "/app/data"},
		{"vaultwarden", "Vaultwarden", "Bitwarden uyumlu parola yöneticisi", "vaultwarden/server:latest", 80, "/data"},
		{"n8n", "n8n", "İş akışı otomasyonu", "docker.n8n.io/n8nio/n8n:latest", 5678, "/home/node/.n8n"},
		{"gitea", "Gitea", "Kendi Git sunucunuz", "gitea/gitea:1", 3000, "/data"},
		{"memos", "Memos", "Hafif not alma uygulaması", "neosmart/memos:stable", 5230, "/var/opt/memos"},
	}
}

// AppBySlug returns a catalog entry.
func AppBySlug(slug string) (AppDef, bool) {
	for _, a := range AppCatalog() {
		if a.Slug == slug {
			return a, true
		}
	}
	return AppDef{}, false
}

// AppOp: list | install | start | stop | remove. install needs App and Domain; the others need ID.
type AppOp struct {
	Op     string `json:"op"`
	App    string `json:"app,omitempty"`
	Domain string `json:"domain,omitempty"`
	ID     string `json:"id,omitempty"`
	Purge  bool   `json:"purge,omitempty"` // remove: also delete the data volume
}

var appIDRe = regexp.MustCompile(`^[a-z0-9-]{3,40}-[0-9a-f]{6}$`)

// ValidAppID reports whether id has the shape of an instance id the agent creates.
func ValidAppID(id string) bool { return appIDRe.MatchString(id) }

// AppInst is an installed app.
type AppInst struct {
	ID      string `json:"id"`
	App     string `json:"app"`
	Domain  string `json:"domain"`
	Port    int    `json:"port"`
	Running bool   `json:"running"`
}

type AppResult struct {
	DockerInstalled bool      `json:"docker_installed"`
	Catalog         []AppDef  `json:"catalog"`
	Installed       []AppInst `json:"installed"`
	Steps           []string  `json:"steps,omitempty"`
}
