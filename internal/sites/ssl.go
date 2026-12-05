package sites

// CertInfo is the state of the certificate Caddy holds (or is still trying to get) for one site name.
type CertInfo struct {
	Domain   string `json:"domain"`
	Issuer   string `json:"issuer,omitempty"`
	NotAfter string `json:"not_after,omitempty"` // RFC 3339
	DaysLeft int    `json:"days_left"`
	Status   string `json:"status"` // ok | expiring | expired | pending
}
