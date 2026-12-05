package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bektos/bektos/internal/sites"
)

// WPInfo inspects a WordPress install without changing it. Plugin and theme code is
// never loaded (--skip-plugins/--skip-themes), so a compromised plugin cannot interfere.
func (l *Linux) WPInfo(domain string) (info sites.WPInfo, err error) {
	domain, err = sites.ValidateDomain(domain)
	if err != nil {
		return info, err
	}
	ctx := context.Background()
	id := ident(domain)
	home := sitesRoot + "/" + domain
	public := home + "/public"
	wp := func(args ...string) (string, error) {
		a := []string{"-u", id, "--", "env", "HOME=" + home, "wp", "--path=" + public, "--skip-plugins", "--skip-themes", "--no-color"}
		return l.H.Run(ctx, "", "runuser", append(a, args...)...)
	}

	out, e := wp("core", "version")
	if e != nil {
		return info, fmt.Errorf("WordPress sürümü okunamadı (bu bir WordPress sitesi mi?)")
	}
	info.Core = lastLine(out)

	if out, e := wp("core", "check-update", "--format=json"); e == nil {
		var upd []struct {
			Version string `json:"version"`
		}
		if json.Unmarshal([]byte(extractJSON(out)), &upd) == nil && len(upd) > 0 {
			info.CoreUpdate = upd[0].Version
		}
	}

	info.Plugins = l.wpList(wp, "plugin")
	info.Themes = l.wpList(wp, "theme")

	// Checksums: wp-cli exits non-zero and lists the files that do not verify.
	out, _ = wp("core", "verify-checksums")
	for _, ln := range strings.Split(out, "\n") {
		if i := strings.Index(ln, "File doesn't verify against checksum: "); i >= 0 {
			info.CoreModified = append(info.CoreModified, strings.TrimSpace(ln[i+len("File doesn't verify against checksum: "):]))
		}
		if i := strings.Index(ln, "File should not exist: "); i >= 0 {
			info.CoreModified = append(info.CoreModified, "(fazladan) "+strings.TrimSpace(ln[i+len("File should not exist: "):]))
		}
	}
	out, _ = wp("plugin", "verify-checksums", "--all", "--format=json")
	var pm []struct {
		Plugin  string `json:"plugin_name"`
		File    string `json:"file"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(extractJSON(out)), &pm) == nil {
		for _, m := range pm {
			if strings.Contains(strings.ToLower(m.Message), "checksum") && strings.Contains(strings.ToLower(m.Message), "not") ||
				strings.Contains(strings.ToLower(m.Message), "added") {
				info.PluginModified = append(info.PluginModified, m.Plugin+": "+m.File)
			}
		}
	}

	// PHP files in uploads are almost always a web shell or a dropped backdoor.
	out, _ = l.H.Run(ctx, "", "runuser", "-u", id, "--", "find", public+"/wp-content/uploads", "-type", "f",
		"(", "-iname", "*.php", "-o", "-iname", "*.phtml", "-o", "-iname", "*.phar", ")", "-print")
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, public+"/") && len(info.UploadsPHP) < 100 {
			info.UploadsPHP = append(info.UploadsPHP, strings.TrimPrefix(f, public+"/"))
		}
	}
	return info, nil
}

func (l *Linux) wpList(wp func(...string) (string, error), kind string) []sites.WPItem {
	out, err := wp(kind, "list", "--format=json", "--fields=name,version,status,update,update_version")
	if err != nil {
		return nil
	}
	var rows []struct {
		Name          string `json:"name"`
		Version       string `json:"version"`
		Status        string `json:"status"`
		Update        string `json:"update"`
		UpdateVersion string `json:"update_version"`
	}
	if json.Unmarshal([]byte(extractJSON(out)), &rows) != nil {
		return nil
	}
	items := make([]sites.WPItem, 0, len(rows))
	for _, r := range rows {
		it := sites.WPItem{Slug: r.Name, Version: r.Version, Status: r.Status}
		if r.Update == "available" {
			it.UpdateVersion = r.UpdateVersion
		}
		items = append(items, it)
	}
	return items
}

// extractJSON drops wp-cli warnings that precede the JSON document (stderr is merged).
func extractJSON(out string) string {
	for _, ln := range strings.Split(out, "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
			return t
		}
	}
	return "null"
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(ls[len(ls)-1])
}
