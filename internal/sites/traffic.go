package sites

// TrafficDay is one day of requests for a site name.
type TrafficDay struct {
	Day      string `json:"day"` // YYYY-MM-DD (UTC)
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
	Errors   int    `json:"errors"` // 5xx responses
}

type SiteTraffic struct {
	Domain   string       `json:"domain"`
	Requests int          `json:"requests"`
	Bytes    int64        `json:"bytes"`
	Errors   int          `json:"errors"`
	Days     []TrafficDay `json:"days"`
}

type TrafficResult struct {
	Enabled bool          `json:"enabled"` // the access log is switched on
	Sites   []SiteTraffic `json:"sites"`
	Note    string        `json:"note,omitempty"`
}

type ServiceState struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
}
