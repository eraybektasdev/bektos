package sites

// UpdOp: list (what is pending, from the package lists already on disk) | check (refresh the lists, then list) | apply (install pending security updates).
type UpdOp struct {
	Op string `json:"op"`
}

type PkgUpdate struct {
	Name     string `json:"name"`
	From     string `json:"from"`
	To       string `json:"to"`
	Security bool   `json:"security"`
}

type UpdResult struct {
	Pending        []PkgUpdate `json:"pending"`
	RebootRequired bool        `json:"reboot_required"`
	Steps          []string    `json:"steps,omitempty"`
}
