package sites

import (
	"fmt"
	"regexp"
	"strings"
)

// MaxFileBytes bounds what the panel will read or write through the file manager.
const MaxFileBytes = 5 << 20

// Limits of the archive and trash operations. They are enforced in the agent (the API checks the cheap ones again).
const (
	MaxZipPaths      = 200     // items in one zip request
	MaxZipBytes      = 1 << 30 // uncompressed bytes to pack at once
	MaxUnzipBytes    = 2 << 30 // uncompressed bytes an archive may expand to
	MaxUnzipFiles    = 100000  // entries in an archive
	MaxTrashEntries  = 500     // items waiting in a site's trash
	TrashKeepDays    = 30      // older trash items are deleted automatically
	trashIDPattern   = `^[0-9]{9,12}-[0-9a-f]{8}$`
	chmodModePattern = `^[0-7]{3,4}$`
)

// FileOp is one file-manager operation inside a site's web root (WordPress, static) or current release (Node/Next).
type FileOp struct {
	Op        string   `json:"op"` // list | read | write | mkdir | rename | delete | chmod | zip | unzip | trash | trash_list | trash_restore | trash_purge | trash_empty
	Path      string   `json:"path"`
	To        string   `json:"to,omitempty"` // rename / zip / unzip / trash_restore target
	Data      []byte   `json:"data,omitempty"`
	Paths     []string `json:"paths,omitempty"`     // zip: the items to pack
	Mode      string   `json:"mode,omitempty"`      // chmod: octal mode (files when Recursive)
	DirMode   string   `json:"dir_mode,omitempty"`  // chmod -R: octal mode for folders
	Recursive bool     `json:"recursive,omitempty"` // chmod: apply to everything under a folder
	Overwrite bool     `json:"overwrite,omitempty"` // unzip: replace files that already exist
	ID        string   `json:"id,omitempty"`        // trash_restore / trash_purge
}

type FileEntry struct {
	Name    string `json:"name"`
	Type    string `json:"type"` // dir | file | link | other
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	Mode    string `json:"mode"`
}

// TrashEntry is one deleted item waiting in the trash.
type TrashEntry struct {
	ID   string `json:"id"`
	Path string `json:"path"` // where it was (relative to the root, starts with /)
	Type string `json:"type"` // dir | file | link
	Size int64  `json:"size"` // bytes (0 when unknown)
	At   int64  `json:"at"`   // unix seconds it was deleted
}

type FileResult struct {
	Entries []FileEntry  `json:"entries,omitempty"`
	Data    []byte       `json:"data,omitempty"`
	Size    int64        `json:"size,omitempty"`
	Trash   []TrashEntry `json:"trash,omitempty"`
	Count   int          `json:"count,omitempty"` // unzip: entries extracted; zip: items packed
	Note    string       `json:"note,omitempty"`  // trash_restore: where the item went
}

var errFilesDry = fmt.Errorf("dry-run modunda dosya yöneticisi çalışmaz (-agent-socket verin)")

func (DryRun) Files(string, FileOp) (FileResult, error) { return FileResult{}, errFilesDry }

var trashIDRe = regexp.MustCompile(trashIDPattern)
var chmodRe = regexp.MustCompile(chmodModePattern)

// ValidTrashID reports whether s has the form the agent generates (timestamp-hex); anything else never reaches a path.
func ValidTrashID(s string) bool { return trashIDRe.MatchString(s) }

// ValidateChmod checks an octal mode and returns it as three digits. The rules keep a site from locking itself out
// or opening itself to every other account on the server: the owner keeps read+write (and search on folders), nobody
// else may write, and setuid/setgid/sticky bits are not accepted.
func ValidateChmod(mode string, dir bool) (string, error) {
	m := strings.TrimSpace(mode)
	if !chmodRe.MatchString(m) {
		return "", fmt.Errorf("geçersiz izin: üç haneli sekizlik sayı yazın (örn. 644 ya da 755)")
	}
	if len(m) == 4 {
		if m[0] != '0' {
			return "", fmt.Errorf("setuid/setgid/sticky bitleri verilemez")
		}
		m = m[1:]
	}
	owner, other := m[0]-'0', m[2]-'0'
	if dir && owner != 7 {
		return "", fmt.Errorf("klasörde sahip izni 7 (okuma, yazma, girme) olmalı; yoksa site kendi klasörüne giremez")
	}
	if !dir && owner&6 != 6 {
		return "", fmt.Errorf("dosyada sahip izni en az 6 (okuma ve yazma) olmalı")
	}
	if other&2 != 0 {
		return "", fmt.Errorf("herkese yazma izni verilemez (sunucudaki başka hesaplar siteyi değiştirebilirdi); 755 / 644 kullanın")
	}
	return m, nil
}
