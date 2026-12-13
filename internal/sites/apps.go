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
//
// Every image is pinned to a content digest (tag@sha256:...): a moved tag or a hijacked registry account
// cannot swap the image of a new install. The tag only says which release line the digest was taken from.
// To update an app, look up the new digest (`docker buildx imagetools inspect <image>:<tag>`), change it
// here and release; the existing instances keep their container until they are reinstalled.
func AppCatalog() []AppDef {
	return []AppDef{
		{"uptime-kuma", "Uptime Kuma", "Site ve servis izleme, kesinti bildirimleri", "louislam/uptime-kuma:1@sha256:70233f4acb5163fd2a59a49909cf01e44415cecff13dba69e3a86647a2919f83", 3001, "/app/data"},
		{"vaultwarden", "Vaultwarden", "Bitwarden uyumlu parola yöneticisi", "vaultwarden/server:1.37.5@sha256:4fe17f415f90087377d37c755e0ea3cf189dcc6794e49cdd2a9adbb4937d9e1f", 80, "/data"},
		{"n8n", "n8n", "İş akışı otomasyonu", "docker.n8n.io/n8nio/n8n:latest@sha256:9a233a6b05e1265c17b6969e4e8514529981cb2b9711c8b8e3d5be2b6b44eb03", 5678, "/home/node/.n8n"},
		{"gitea", "Gitea", "Kendi Git sunucunuz", "gitea/gitea:1@sha256:87a67ee09d3ae0d1df5fda5dcda3e2a1f9236a45b0a59025d6e00e46adc43bef", 3000, "/data"},
		{"memos", "Memos", "Hafif not alma uygulaması", "ghcr.io/usememos/memos:stable@sha256:544d36b5f2a0747addb16e320bd601fddf626e29d71ddcbd371c3443c2636274", 5230, "/var/opt/memos"},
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

// AppOp: list | install | start | stop | remove | open. install needs App and Domain; the others need ID.
// open lifts the first-setup password gate (basic_auth) that install puts in front of the app.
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
	Gated   bool   `json:"gated,omitempty"` // vhost still sits behind the first-setup basic_auth
	// Hardened: installed by an agent that pinned the image, dropped capabilities and put the first-setup gate in
	// front. A record without it is an older install (no gate was ever there, container flags unknown/unrestricted).
	Hardened bool `json:"hardened,omitempty"`
}

type AppResult struct {
	DockerInstalled bool      `json:"docker_installed"`
	Catalog         []AppDef  `json:"catalog"`
	Installed       []AppInst `json:"installed"`
	Steps           []string  `json:"steps,omitempty"`
	// GateUser/GatePass: the one-time basic_auth login install put in front of the app (shown once, never stored).
	GateUser string `json:"gate_user,omitempty"`
	GatePass string `json:"gate_pass,omitempty"`
}
