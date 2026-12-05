package sites

// CacheOp: status | enable | disable | flush (WordPress object cache on Redis)
type CacheOp struct {
	Op string `json:"op"`
}

type CacheResult struct {
	RedisInstalled bool     `json:"redis_installed"`
	Enabled        bool     `json:"enabled"`   // the site is configured for the cache
	Connected      bool     `json:"connected"` // the plugin reports a working connection
	Steps          []string `json:"steps,omitempty"`
}
