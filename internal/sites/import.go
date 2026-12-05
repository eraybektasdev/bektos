package sites

import "regexp"

// ImportOp names an archive that was uploaded to the server's incoming folder.
type ImportOp struct {
	File string `json:"file"`
}

var importNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,119}$`)

// ValidImportName allows plain file names only (no path), ending in a supported archive extension.
func ValidImportName(n string) bool {
	if !importNameRe.MatchString(n) {
		return false
	}
	for _, ext := range []string{".tar.gz", ".tgz", ".tar", ".zip", ".tar.zst", ".tzst", ".tar.bz2", ".tbz2", ".tar.xz", ".txz"} {
		if len(n) > len(ext) && n[len(n)-len(ext):] == ext {
			return true
		}
	}
	return false
}
