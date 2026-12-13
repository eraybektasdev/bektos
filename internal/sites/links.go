package sites

// LinkEvent is what the periodic served-tree link check reports: a symbolic link under a site's public/ folder
// that points out of the site to something the site's own user cannot read (so only the web server could, for
// example another site's files). Removed says whether the link could be deleted.
type LinkEvent struct {
	Domain  string `json:"domain"`
	Path    string `json:"path"`   // relative to the site folder
	Target  string `json:"target"` // where it resolved to
	Removed bool   `json:"removed"`
	// Scan, when set, is not a link at all: the check of this site (Domain empty: of the whole sweep) could not be
	// completed and says why. Nothing is known about the unchecked part.
	Scan string `json:"scan,omitempty"`
}
